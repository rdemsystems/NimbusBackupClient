//go:build windows

package pbscommon

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// storesWindowsLinks: a Windows folder backup stores symbolic links and
// junctions as links (pxar symlink entries, with their kind in the metadata
// record) instead of leaving them out.
const storesWindowsLinks = true

// isLinkEntry reports whether fi (from os.Lstat of path) is a link the walk
// must not follow or open: a symbolic link, or a junction (mount point).
//
// Go 1.23 and later no longer report a junction as os.ModeSymlink on
// Windows: it is os.ModeIrregular, which the ModeSymlink checks here missed.
// A junction was then opened as a file, and Windows' own deny-listed ones
// (Documents\My Music, My Pictures, My Videos, AppData's "Application
// Data") failed with "Access is denied" as read errors, making the run
// partial. Other irregular entries (OneDrive placeholders, deduplicated
// files) hold data and are still read: only a reparse tag that names
// another place (a name surrogate, as junctions and symbolic links have) is
// a link.
func isLinkEntry(path string, fi os.FileInfo) bool {
	if fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if fi.Mode()&os.ModeIrregular == 0 {
		return false
	}
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	if !ok || d.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false
	}
	return reparseNameSurrogate(path)
}

// reparseNameSurrogate reads path's reparse tag (FindFirstFile gives it in
// dwReserved0) and reports whether it is a name surrogate (bit 29), as
// IO_REPARSE_TAG_MOUNT_POINT and IO_REPARSE_TAG_SYMLINK are.
func reparseNameSurrogate(path string) bool {
	p, err := syscall.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return false
	}
	var fd syscall.Win32finddata
	h, err := syscall.FindFirstFile(p, &fd)
	if err != nil {
		return false
	}
	syscall.FindClose(h)
	return fd.Reserved0&0x20000000 != 0
}

const (
	reparseTagMountPoint = 0xA0000003 // IO_REPARSE_TAG_MOUNT_POINT (junction)
	reparseTagSymlink    = 0xA000000C // IO_REPARSE_TAG_SYMLINK
	fsctlGetReparsePoint = 0x000900A8
	fsctlSetReparsePoint = 0x000900A4
	symlinkFlagRelative  = 1
	maxReparseBuffer     = 16 * 1024 // MAXIMUM_REPARSE_DATA_BUFFER_SIZE
)

// errNotALink is returned by ReadWindowsLink for a reparse point that is not
// a symbolic link or junction.
var errNotALink = errors.New("not a symbolic link or junction")

// ReadWindowsLink reads the reparse point of the symbolic link or junction at
// path (never following it) and returns what is needed to make it again.
func ReadWindowsLink(path string) (*LinkMeta, uint32, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return nil, 0, err
	}
	// No access rights are needed to read a reparse point: Windows' own
	// junctions deny everyone listing them, which this does not need.
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, 0, err
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, maxReparseBuffer)
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlGetReparsePoint, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, 0, err
	}
	lm, tag, err := parseReparseBuffer(buf[:n])
	if err != nil {
		return nil, tag, err
	}
	if lm.Kind == LinkKindFile {
		// The kind of a symbolic link is set when it is made (mklink or
		// mklink /D) and kept in the directory attribute of the link itself.
		var fd windows.Win32finddata
		if fh, ferr := windows.FindFirstFile(p, &fd); ferr == nil {
			windows.FindClose(fh)
			if fd.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
				lm.Kind = LinkKindDir
			}
		}
	}
	return lm, tag, nil
}

// parseReparseBuffer decodes a REPARSE_DATA_BUFFER of a symbolic link or a
// junction. A symbolic link comes back as LinkKindFile; the caller tells a
// folder link by its directory attribute.
func parseReparseBuffer(b []byte) (*LinkMeta, uint32, error) {
	if len(b) < 8 {
		return nil, 0, fmt.Errorf("reparse data too short (%d bytes)", len(b))
	}
	tag := binary.LittleEndian.Uint32(b[0:4])
	dataLen := int(binary.LittleEndian.Uint16(b[4:6]))
	if 8+dataLen > len(b) {
		return nil, tag, fmt.Errorf("reparse data length %d past the buffer", dataLen)
	}
	d := b[8 : 8+dataLen]
	var hdr int
	lm := &LinkMeta{}
	switch tag {
	case reparseTagMountPoint:
		hdr = 8
		lm.Kind = LinkKindJunction
	case reparseTagSymlink:
		hdr = 12
		lm.Kind = LinkKindFile
		if len(d) >= 12 {
			lm.Relative = binary.LittleEndian.Uint32(d[8:12])&symlinkFlagRelative != 0
		}
	default:
		return nil, tag, errNotALink
	}
	if len(d) < hdr {
		return nil, tag, fmt.Errorf("reparse data too short for its kind")
	}
	subOff := int(binary.LittleEndian.Uint16(d[0:2]))
	subLen := int(binary.LittleEndian.Uint16(d[2:4]))
	prOff := int(binary.LittleEndian.Uint16(d[4:6]))
	prLen := int(binary.LittleEndian.Uint16(d[6:8]))
	names := d[hdr:]
	str := func(off, n int) (string, error) {
		if off < 0 || n < 0 || off+n > len(names) || n%2 != 0 {
			return "", fmt.Errorf("reparse name outside the buffer")
		}
		u := make([]uint16, n/2)
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(names[off+2*i:])
		}
		return string(utf16.Decode(u)), nil
	}
	var err error
	if lm.Sub, err = str(subOff, subLen); err != nil {
		return nil, tag, err
	}
	if lm.Print, err = str(prOff, prLen); err != nil {
		return nil, tag, err
	}
	return lm, tag, nil
}

// buildReparseBuffer makes the REPARSE_DATA_BUFFER for lm (the reverse of
// parseReparseBuffer). A junction's names end in NUL, as Windows requires.
func buildReparseBuffer(lm *LinkMeta) []byte {
	sub := utf16.Encode([]rune(lm.Sub))
	pr := utf16.Encode([]rune(lm.Print))
	tag := uint32(reparseTagSymlink)
	hdr := 12
	nul := 0
	if lm.Kind == LinkKindJunction {
		tag, hdr, nul = reparseTagMountPoint, 8, 1
	}
	subBytes := 2 * len(sub)
	prBytes := 2 * len(pr)
	names := make([]byte, subBytes+2*nul+prBytes+2*nul)
	for i, c := range sub {
		binary.LittleEndian.PutUint16(names[2*i:], c)
	}
	prOff := subBytes + 2*nul
	for i, c := range pr {
		binary.LittleEndian.PutUint16(names[prOff+2*i:], c)
	}
	data := make([]byte, hdr, hdr+len(names))
	binary.LittleEndian.PutUint16(data[0:], 0)
	binary.LittleEndian.PutUint16(data[2:], uint16(subBytes))
	binary.LittleEndian.PutUint16(data[4:], uint16(prOff))
	binary.LittleEndian.PutUint16(data[6:], uint16(prBytes))
	if lm.Kind != LinkKindJunction && lm.Relative {
		binary.LittleEndian.PutUint32(data[8:], symlinkFlagRelative)
	}
	data = append(data, names...)
	out := make([]byte, 8, 8+len(data))
	binary.LittleEndian.PutUint32(out[0:], tag)
	binary.LittleEndian.PutUint16(out[4:], uint16(len(data)))
	return append(out, data...)
}

// LinkTargetText is the target a Windows link is stored with in the archive
// (the pxar symlink record): its print name, as dir and mklink show it, or,
// when it has none, its substitute name in the usual form (\??\C:\x is
// C:\x, \??\UNC\server\share is \\server\share).
func LinkTargetText(lm *LinkMeta) string {
	if lm.Print != "" {
		return lm.Print
	}
	return plainNTPath(lm.Sub)
}

// plainNTPath turns an NT path (\??\C:\x) into the usual form.
func plainNTPath(s string) string {
	switch {
	case strings.HasPrefix(s, `\??\UNC\`):
		return `\\` + s[len(`\??\UNC\`):]
	case strings.HasPrefix(s, `\??\`):
		return s[len(`\??\`):]
	}
	return s
}

// writeWindowsLink stores a Windows symbolic link or junction as a pxar
// symlink entry holding its target text. Its kind and exact names go into
// the metadata record (the collector reads them again); it is never followed.
func (a *PXARArchive) writeWindowsLink(path, basename string, info os.FileInfo) (CatalogFile, error) {
	lm, _, err := ReadWindowsLink(path)
	if err != nil {
		a.addReadError(fmt.Sprintf("Cannot read link: %s (Error: %v)", path, err))
		return CatalogFile{}, nil
	}
	if a.MetaCollector != nil {
		if err := a.MetaCollector.Collect(path, info, false); err != nil {
			a.skip(
				fmt.Sprintf("Metadata collect failed for link %s: %v", path, err))
		}
	}
	return a.writeSymlinkRecord(basename, info, LinkTargetText(lm))
}

// ---- Restore -----------------------------------------------------------------

const (
	symbolicLinkFlagDirectory               = 0x1
	symbolicLinkFlagAllowUnprivilegedCreate = 0x2
)

// windowsLinkFor works out how to make the link of archive entry e on
// Windows: from its recorded LinkMeta when there is one, else (a link from
// a Linux backup, or a Windows one restored without its metadata record)
// from the target text, a folder link when the target is a folder. With a
// guard (SetLinkGuard, the web page's restores), a target on another
// computer (\\server\share, \??\UNC\..., a device path, a network drive) is
// not looked at, nor one the guard refuses: that link is a folder link.
// Without one (the app) the target is looked at as before. reason is set
// when it cannot be made here.
func windowsLinkFor(e PXARTreeEntry, lm *LinkMeta, fullPath string, guard func(string) string) (out *LinkMeta, reason string) {
	if lm != nil && (lm.Kind == LinkKindFile || lm.Kind == LinkKindDir || lm.Kind == LinkKindJunction) {
		c := *lm
		return &c, ""
	}
	t := e.LinkTarget
	if t == "" {
		return nil, "symbolic link with no target"
	}
	if strings.HasPrefix(t, "/") {
		return nil, fmt.Sprintf("symbolic link to %s, an absolute path of another system, not made on Windows", t)
	}
	t = strings.ReplaceAll(t, "/", `\`)
	out = &LinkMeta{Kind: LinkKindFile, Print: t, Sub: t}
	if windowsAbsolute(t) {
		out.Sub = `\??\` + t
		if strings.HasPrefix(t, `\\`) {
			out.Sub = `\??\UNC\` + t[2:]
		}
	} else {
		out.Relative = true
	}
	resolved := t
	if out.Relative {
		resolved = joinDir(fullPath, t)
	}
	switch {
	case guard != nil && (linkTargetRemote(resolved) || guard(resolved) != ""):
		out.Kind = LinkKindDir
	default:
		if fi, err := os.Stat(OSPath(resolved)); err == nil && fi.IsDir() {
			out.Kind = LinkKindDir
		}
	}
	return out, ""
}

// linkTargetRemote reports whether the link target t may be on another
// computer, so that looking at it would reach that computer: a share or
// device path (\\..., \??\..., also \??\C:\, which a link target is not
// given as in text), a drive-relative one (D:x) or a network drive letter.
func linkTargetRemote(t string) bool {
	if strings.HasPrefix(t, `\\`) || strings.HasPrefix(t, `\??\`) || strings.HasPrefix(t, `//`) {
		return true
	}
	if len(t) < 2 || t[1] != ':' {
		return false
	}
	if len(t) == 2 || (t[2] != '\\' && t[2] != '/') {
		return true
	}
	p, err := windows.UTF16PtrFromString(t[:2] + `\`)
	return err != nil || windows.GetDriveType(p) == windows.DRIVE_REMOTE
}

// linkTargetPath is where a link at link leading to target points, as a
// plain path: an NT one (\??\C:\x, \??\UNC\server\share) in its usual form,
// a rooted one (\Data) on the link's own drive, a relative one beside the
// link. The names are kept as they are (a dot or a space at the end too).
func linkTargetPath(link, target string) string {
	t := plainNTPath(strings.ReplaceAll(target, "/", `\`))
	switch {
	case strings.HasPrefix(t, `\\?\`):
		return t
	case windowsAbsolute(t):
		return t
	case strings.HasPrefix(t, `\`):
		return filepath.VolumeName(strings.TrimPrefix(link, `\\?\`)) + t
	case len(t) >= 2 && t[1] == ':':
		// D:x: relative to a folder only Windows knows; taken from the top.
		return t[:2] + `\` + t[2:]
	}
	return joinDir(link, t)
}

// joinDir resolves a relative link target against the folder holding link.
func joinDir(link, rel string) string {
	dir := link
	if i := strings.LastIndexAny(dir, `\/`); i >= 0 {
		dir = dir[:i]
	}
	return dir + `\` + rel
}

// windowsAbsolute reports whether t is an absolute Windows path (C:\x,
// \\server\share, \??\C:\x).
func windowsAbsolute(t string) bool {
	if strings.HasPrefix(t, `\\`) || strings.HasPrefix(t, `\??\`) {
		return true
	}
	return len(t) >= 3 && t[1] == ':' && (t[2] == '\\' || t[2] == '/')
}

// createWindowsLink makes the link of archive entry e at fullPath, the last
// step of a restore (see pendingLink): a junction as a folder with a mount
// point reparse point, a symbolic link with CreateSymbolicLink, then given
// the recorded names exactly. Its own time is set; its permissions and
// attributes follow with the rest of the metadata.
func (pr *PXARReader) createWindowsLink(e PXARTreeEntry, fullPath string, overwrite bool) PXARExtractedFile {
	skip := func(reason string, expected bool) PXARExtractedFile {
		return PXARExtractedFile{Path: fullPath, Skipped: true, Expected: expected, Ext: &PXARFileExtras{SkipReason: reason}}
	}
	var recorded *LinkMeta
	if pr.linkInfo != nil {
		recorded = pr.linkInfo(e.Path)
	}
	lm, why := windowsLinkFor(e, recorded, fullPath, pr.linkGuard)
	if lm == nil {
		return skip(why, true)
	}
	// Where it leads, as Windows will take it: the substitute name for an
	// absolute link or junction, the target text beside it for a relative one.
	target := LinkTargetText(lm)
	if !lm.Relative && lm.Sub != "" {
		target = lm.Sub
	}
	if why := LinkTargetRefused(pr.placeGuard, fullPath, target); why != "" {
		return skip(why, false)
	}
	osp := OSPath(fullPath)
	if why := pr.shortNameInWay(e.Path, fullPath); why != "" {
		return skip(why, false)
	}
	if err := pr.writableDir(OSPath(parentOf(fullPath))); err != nil {
		return skip(fmt.Sprintf("mkdir parent: %v", err), false)
	}
	mk, replaced := func() error { return makeWindowsLink(osp, lm) }, false
	if fi, err := os.Lstat(osp); err == nil {
		// Never in the place of a file or link this restore just made.
		if why, expected := pr.inTheWay(e.Path, fullPath, overwrite); why != "" {
			return skip(why, expected)
		}
		if fi.IsDir() && !isLinkEntry(fullPath, fi) {
			return skip("a folder already exists at the link path", false)
		}
		link := mk
		mk, replaced = func() error { return ReplaceWith(osp, link) }, true
	}
	if err := mk(); err != nil {
		if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			return skip("symbolic link not made: Windows allows it only to administrators, or with Developer Mode on", true)
		}
		return skip(fmt.Sprintf("link: %v", err), false)
	}
	pr.noteLink(fullPath, replaced)
	pr.noteCaseName(fullPath)
	if !pr.keepNewTimes && (e.ModTimeSet || e.ModTime != 0) {
		setWindowsLinkTime(osp, e.ModTime, e.ModNanos)
	}
	return PXARExtractedFile{
		Path: fullPath, ArchivePath: e.Path,
		Mode: os.ModeSymlink | 0777, ModTime: e.ModTime, ModNanos: e.ModNanos, ModTimeSet: e.ModTimeSet,
		Ext: extrasOf(PXARFileExtras{LinkTarget: LinkTargetText(lm), LinkKind: lm.Kind}),
		// The recorded owner, for a Unix archive (WriteUnixPermsScript).
		RawMode: e.Mode, UID: e.UID, GID: e.GID, FixedPerms: pr.fixedFileMode != 0,
	}
}

func parentOf(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i > 0 {
		return p[:i]
	}
	return p
}

// makeWindowsLink makes the link lm describes at osp (which must not exist).
func makeWindowsLink(osp string, lm *LinkMeta) error {
	if lm.Kind == LinkKindJunction {
		if err := os.Mkdir(osp, 0o755); err != nil {
			return err
		}
		if err := setReparsePoint(osp, lm); err != nil {
			_ = os.Remove(osp)
			return err
		}
		return nil
	}
	target := lm.Print
	if target == "" {
		target = plainNTPath(lm.Sub)
	}
	flags := uint32(symbolicLinkFlagAllowUnprivilegedCreate)
	if lm.Kind == LinkKindDir {
		flags |= symbolicLinkFlagDirectory
	}
	p, err := windows.UTF16PtrFromString(APIPath(osp))
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	err = windows.CreateSymbolicLink(p, t, flags)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		// Windows before 10 1703 does not know the unprivileged flag.
		err = windows.CreateSymbolicLink(p, t, flags&^symbolicLinkFlagAllowUnprivilegedCreate)
	}
	if err != nil {
		return err
	}
	// CreateSymbolicLink sets its own substitute name (\??\C:\x for C:\x).
	// When the recorded one differs (made by another tool), put the recorded
	// names on as they were. Best effort: the link already works.
	if lm.Sub != "" {
		if got, _, rerr := ReadWindowsLink(osp); rerr == nil && (got.Sub != lm.Sub || got.Print != lm.Print || got.Relative != lm.Relative) {
			_ = setReparsePoint(osp, lm)
		}
	}
	return nil
}

// setReparsePoint puts lm's reparse data on the folder or file at osp.
func setReparsePoint(osp string, lm *LinkMeta) error {
	p, err := windows.UTF16PtrFromString(APIPath(osp))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	buf := buildReparseBuffer(lm)
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlSetReparsePoint, &buf[0], uint32(len(buf)), nil, 0, &n, nil); err != nil {
		return fmt.Errorf("set reparse point: %w", err)
	}
	return nil
}

// setWindowsLinkTime sets the link's own modification time, not its target's.
func setWindowsLinkTime(osp string, secs int64, nanos uint32) {
	p, err := windows.UTF16PtrFromString(APIPath(osp))
	if err != nil {
		return
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	ft := windows.NsecToFiletime(secs*1e9 + int64(nanos))
	_ = windows.SetFileTime(h, nil, &ft, &ft)
}

// clearReadOnlyAttr lets an existing read-only link be replaced.
func clearReadOnlyAttr(osp string) {
	p, err := windows.UTF16PtrFromString(APIPath(osp))
	if err != nil {
		return
	}
	if a, err := windows.GetFileAttributes(p); err == nil && a&windows.FILE_ATTRIBUTE_READONLY != 0 {
		_ = windows.SetFileAttributes(p, a&^windows.FILE_ATTRIBUTE_READONLY)
	}
}

// OpenLinkHandle opens the link at path itself (never its target) with the
// given access, for setting its own permissions, attributes and times.
func OpenLinkHandle(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// SetLinkAttributes sets the file attributes (read-only, hidden, system,
// archive, not content indexed) of the link at path itself, not of its
// target. Windows' own junctions carry hidden, system and not indexed.
func SetLinkAttributes(path string, attrs uint32) error {
	h, err := OpenLinkHandle(path, windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	type fileBasicInfo struct {
		CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
		FileAttributes                                          uint32
		_                                                       uint32
	}
	var bi fileBasicInfo // zero times: left as they are
	a := attrs & (windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM |
		windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED)
	if a == 0 {
		a = windows.FILE_ATTRIBUTE_NORMAL
	}
	bi.FileAttributes = a
	return windows.SetFileInformationByHandle(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&bi)), uint32(unsafe.Sizeof(bi)))
}
