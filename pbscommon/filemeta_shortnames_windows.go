//go:build windows

package pbscommon

import (
	"errors"
	"fmt"
	"hash/fnv"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Short (8.3) names put back by a restore.
//
// Windows gives each restored file a short name by itself, in the order the
// files are made, so of several files with similar names each may end up with
// the one another had in the backup (CHECKL~1.TXT and CHECKL~2.TXT the other
// way round). Each wrong name is then held by a file that needs another one
// itself, and Windows refuses a name that is in use. So the files of a folder
// whose name is not as recorded are noted while the first pass goes through
// the items, and put right together once the pass has left the folder: where
// another file this restore wrote holds a name, the two exchange theirs. A
// file that is not part of the restore never loses its short name, and
// neither does a restored file that has the one recorded for it.

const (
	// shortNameAccess is what Windows wants of a handle to set a short name on
	// it, next to the Restore privilege. With DELETE alone it answers "Access
	// is denied" whatever the file. GENERIC_WRITE and DELETE, as its
	// documentation says, works too, but a read-only file cannot be opened
	// for writing.
	shortNameAccess = windows.DELETE | windows.FILE_WRITE_ATTRIBUTES | windows.SYNCHRONIZE

	// shortNameGiveUp failures in a row, for other reasons than a name in use,
	// and the rest is left: a server's file system that keeps no short names.
	shortNameGiveUp = 200

	fsctlQueryPersistentVolumeState = 0x9023C
	volumeShortNameCreationDisabled = 0x1
)

var errShortNameInUse = errors.New("the short name is in use")

func openForShortName(path string) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(LongPath(path))
	if err != nil {
		return 0, err
	}
	return windows.CreateFile(p, shortNameAccess,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

// setShortName gives an open file or folder a short name; "" takes it away.
func setShortName(h windows.Handle, short string) error {
	if err := procSetFileShortNameW.Find(); err != nil {
		return err
	}
	s, err := windows.UTF16PtrFromString(short)
	if err != nil {
		return err
	}
	if r, _, e := procSetFileShortNameW.Call(uintptr(h), uintptr(unsafe.Pointer(s))); r == 0 {
		return e
	}
	return nil
}

// applyShortName gives one file or folder a short name, if nothing else in its
// folder has it.
func applyShortName(path, short string) error {
	restorePrivileges()
	// Most restored files get the same short name back by themselves: read it
	// before opening the file for the change.
	if strings.EqualFold(shortNameOf(OSPath(path)), short) {
		return nil
	}
	h, err := openForShortName(path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return setShortName(h, short)
}

// shortNameHolder returns the file in dir that has short as its short name,
// "" when none has (or it is some file's only name).
func shortNameHolder(dir, short string) string {
	if strings.ContainsAny(short, `\/:*?"<>|`) {
		return ""
	}
	p, err := windows.UTF16PtrFromString(LongPath(filepath.Join(dir, short)))
	if err != nil {
		return ""
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return ""
	}
	_ = windows.FindClose(h)
	if !strings.EqualFold(windows.UTF16ToString(fd.AlternateFileName[:]), short) {
		return ""
	}
	return windows.UTF16ToString(fd.FileName[:])
}

// shortNames puts back the short names of one apply (applyFileMeta).
type shortNames struct {
	res       *FileMetaApplyResult
	cancelled func() bool // asked before each name: a folder may have a million
	// open are the folders the pass is in, each inside the one before it.
	open []*shortNameDir
	// kept are folders the pass has left with a name still in use: files of
	// theirs may come later in the list (symbolic links come last, and a
	// parallel extraction lists files as they are done).
	kept map[string]*shortNameDir
	vols map[string]error // what volumeShortNames said, by volume
	stop error            // why no more names are set
	fail int              // failures in a row
	// guard is the restore's place guard (WithPlaceGuard), asked right
	// before a name is set: the pass may set it after leaving the folder.
	guard func(string) string
}

// setGuard gives the names the restore's place guard (may be nil).
func (s *shortNames) setGuard(g func(string) string) { s.guard = g }

// shortNameDir is a folder with names to put right.
type shortNameDir struct {
	path string
	todo []shortNameItem
	// movable are the restored files in it whose short name may go to another:
	// those in todo, and those the backup recorded none for. By a hash of the
	// name, 16 bytes each, as a folder may have a million files.
	movable map[shortNameKey]struct{}
	off     error // the volume takes no short names
}

type shortNameKey [16]byte

type shortNameItem struct{ path, short string }

func shortNameKeyOf(name string) (k shortNameKey) {
	h := fnv.New128a()
	_, _ = h.Write([]byte(name))
	h.Sum(k[:0])
	return k
}

func newShortNames(res *FileMetaApplyResult, cancelled func() bool) *shortNames {
	return &shortNames{res: res, cancelled: cancelled, kept: map[string]*shortNameDir{}, vols: map[string]error{}}
}

// add takes the next item of the pass: a name that is already right is
// counted, one that is not is put right when the pass leaves the folder.
func (s *shortNames) add(it *FileMetaItem) {
	dir, base := filepath.Dir(it.Path), filepath.Base(it.Path)
	for n := len(s.open); n > 0 && !inFolder(s.open[n-1].path, dir); n = len(s.open) {
		d := s.open[n-1]
		s.open = s.open[:n-1]
		if s.settle(d); len(d.todo) > 0 {
			s.kept[d.path] = d
		}
	}
	e := &it.Entry
	if e.ShortName == "" || it.IsLink() {
		if hasShortName(base) && (e.Attrs != 0 || it.IsLink()) {
			s.dir(dir).movable[shortNameKeyOf(base)] = struct{}{}
		}
		return
	}
	if n := len(s.open); n > 0 && s.open[n-1].path == dir && s.open[n-1].off != nil {
		s.failed(it.Path, s.open[n-1].off)
		return
	}
	cur := shortNameOf(OSPath(it.Path))
	if strings.EqualFold(cur, e.ShortName) {
		s.res.ShortNames++
		return
	}
	d := s.dir(dir)
	if cur == "" {
		// Windows gave it none: are they switched off here?
		if d.off = s.volume(dir); d.off != nil {
			s.failed(it.Path, d.off)
			return
		}
	}
	d.todo = append(d.todo, shortNameItem{path: it.Path, short: e.ShortName})
	d.movable[shortNameKeyOf(base)] = struct{}{}
}

// inFolder reports whether dir is folder or inside it.
func inFolder(folder, dir string) bool {
	return strings.HasPrefix(dir, folder) &&
		(len(dir) == len(folder) || strings.HasSuffix(folder, `\`) || dir[len(folder)] == '\\')
}

// dir returns the record of a folder the pass is in.
func (s *shortNames) dir(path string) *shortNameDir {
	if n := len(s.open); n > 0 && s.open[n-1].path == path {
		return s.open[n-1]
	}
	d := s.kept[path]
	if d != nil {
		delete(s.kept, path)
	} else {
		d = &shortNameDir{path: path, movable: map[shortNameKey]struct{}{}}
	}
	s.open = append(s.open, d)
	return d
}

// finish puts right what is left once the pass is done. False: it was
// cancelled first.
func (s *shortNames) finish() bool {
	last := s.open
	for _, d := range s.kept {
		last = append(last, d)
	}
	s.open, s.kept = nil, nil
	sort.Slice(last, func(i, j int) bool { return last[i].path < last[j].path })
	for _, d := range last {
		s.settle(d)
		for _, it := range d.todo {
			if s.cancelled() {
				return false
			}
			by := "another file has it, or it is another file's own name"
			if h := shortNameHolder(d.path, it.short); h != "" {
				by = fmt.Sprintf("%s has it and keeps it", h)
			}
			s.failed(it.path, fmt.Errorf("the short name %s is in use: %s", it.short, by))
		}
	}
	return true
}

func (s *shortNames) failed(path string, err error) {
	s.res.ShortNamesFailed++
	if s.res.ShortNameErr == "" {
		s.res.ShortNameErr = path + ": " + err.Error()
	}
}

// settle puts the names of a folder right and leaves in todo those that are in
// use by a file that may not give them up, and when cancelled the rest.
func (s *shortNames) settle(d *shortNameDir) {
	if len(d.todo) == 0 {
		return
	}
	off := s.volume(d.path)
	left := d.todo[:0]
	for i, it := range d.todo {
		if s.cancelled() { // between names, so no exchange is left half done
			left = append(left, d.todo[i:]...)
			break
		}
		err := off
		if err == nil {
			err = s.put(d, it)
		}
		switch {
		case err == nil:
			s.res.ShortNames++
			delete(d.movable, shortNameKeyOf(filepath.Base(it.path)))
		case errors.Is(err, errShortNameInUse):
			left = append(left, it)
		default:
			s.failed(it.path, err)
		}
	}
	d.todo = left
}

// put gives one file its recorded short name.
func (s *shortNames) put(d *shortNameDir, it shortNameItem) error {
	if s.stop != nil {
		return s.stop
	}
	if why := guardAsk(s.guard, it.path); why != "" {
		return errors.New(why)
	}
	h, err := openForShortName(it.path)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	err = setShortName(h, it.short)
	switch {
	case err == nil:
		s.fail = 0
		return nil
	case errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD):
		s.stop = err // the same for every file
		return err
	case !errors.Is(err, windows.ERROR_ALREADY_EXISTS):
		if s.fail++; s.fail >= shortNameGiveUp {
			s.stop = err
		}
		return err
	}

	// In use: by a restored file that can have this one's instead?
	s.fail = 0
	name := shortNameHolder(d.path, it.short)
	if _, ok := d.movable[shortNameKeyOf(name)]; name == "" || !ok {
		return errShortNameInUse
	}
	other, err := openForShortName(filepath.Join(d.path, name))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(other)
	had := shortNameOf(OSPath(it.path))
	if err := setShortName(other, ""); err != nil {
		return err
	}
	if err := setShortName(h, it.short); err != nil {
		_ = setShortName(other, it.short)
		return err
	}
	if had != "" {
		// So it is not without one until its own turn.
		_ = setShortName(other, had)
	}
	return nil
}

// volume reports why the volume of a folder takes no short names, nil when it
// does. Where they are switched off they are left off: Windows would let them
// be set one by one, but each makes the folders slower, which is why they were
// switched off.
func (s *shortNames) volume(dir string) error {
	p, err := windows.UTF16PtrFromString(APIPath(dir))
	if err != nil {
		return nil
	}
	buf := make([]uint16, len(dir)+64) // at most the folder itself
	if windows.GetVolumePathName(p, &buf[0], uint32(len(buf))) != nil {
		return nil
	}
	root := windows.UTF16ToString(buf)
	why, ok := s.vols[root]
	if !ok {
		why = volumeShortNames(root)
		s.vols[root] = why
	}
	return why
}

// volumeShortNames is volume for a volume's top folder (C:\).
func volumeShortNames(root string) error {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil
	}
	var fs [64]uint16
	if windows.GetVolumeInformation(p, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) != nil {
		return nil
	}
	if name := windows.UTF16ToString(fs[:]); name != "NTFS" {
		return fmt.Errorf("a short name cannot be set on a %s volume", name)
	}
	if t := windows.GetDriveType(p); t != windows.DRIVE_FIXED && t != windows.DRIVE_REMOVABLE && t != windows.DRIVE_RAMDISK {
		return nil // another computer's: only trying shows it
	}
	errOff := errors.New("short names are switched off on this volume")
	// 0: on everywhere, 1: off everywhere, 2: each volume its own, 3: off but
	// for the system volume.
	mode := uint64(2)
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\FileSystem`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("NtfsDisable8dot3NameCreation"); err == nil {
			mode = v
		}
		_ = k.Close()
	}
	switch mode {
	case 0:
		return nil
	case 1:
		return errOff
	case 3:
		if win, err := windows.GetSystemWindowsDirectory(); err == nil && strings.EqualFold(strings.TrimPrefix(root, `\\?\`), filepath.VolumeName(win)+`\`) {
			return nil
		}
		return errOff
	}
	// Asked of the volume itself (\\?\Volume{...}), not of its top folder. Only
	// an administrator may; for others the names are tried.
	if p, err = windows.UTF16PtrFromString(strings.TrimPrefix(root, `\\?\`)); err != nil {
		return nil
	}
	var name [64]uint16
	if windows.GetVolumeNameForVolumeMountPoint(p, &name[0], uint32(len(name))) != nil {
		return nil
	}
	if p, err = windows.UTF16PtrFromString(strings.TrimSuffix(windows.UTF16ToString(name[:]), `\`)); err != nil {
		return nil
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	// FILE_FS_PERSISTENT_VOLUME_INFORMATION, both ways.
	info := struct{ VolumeFlags, FlagMask, Version, Reserved uint32 }{FlagMask: volumeShortNameCreationDisabled, Version: 1}
	b, size := (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))
	var n uint32
	if windows.DeviceIoControl(h, fsctlQueryPersistentVolumeState, b, size, b, size, &n, nil) == nil && info.VolumeFlags&volumeShortNameCreationDisabled != 0 {
		return errOff
	}
	return nil
}
