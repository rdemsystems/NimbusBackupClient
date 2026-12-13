//go:build windows

package pbscommon

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// More NTFS details of a file or folder, beyond permissions, attributes and
// times: the short (8.3) name, the case-sensitive folder flag, the object ID,
// the reparse tag of cloud placeholders and deduplicated files, and the
// encrypted flag of a folder. Capture is best effort and cheap; restore puts
// back what the volume and the account allow, and says once what it could not.

var (
	procNtQueryInformationFile = modntdll.NewProc("NtQueryInformationFile")
	procNtSetInformationFile   = modntdll.NewProc("NtSetInformationFile")
	procSetFileShortNameW      = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetFileShortNameW")
	procEncryptFileW           = modadvapi32EFS.NewProc("EncryptFileW")
)

const (
	fileCaseSensitiveInformation = 71 // FILE_INFORMATION_CLASS
	fileCSFlagCaseSensitiveDir   = 1
	fsctlGetObjectID             = 0x9009C
	fsctlSetObjectID             = 0x90098
	objectIDBufferSize           = 64 // FILE_OBJECTID_BUFFER

	attrPinned     = 0x80000
	attrUnpinned   = 0x100000
	attrRecallOpen = 0x40000
	attrRecallData = 0x400000
	// attrRecallBits say a cloud file's content is not on this computer; they
	// describe a state and cannot be set.
	attrRecallBits = attrRecallOpen | attrRecallData
)

// queryCaseSensitive reports whether an open folder is case sensitive.
func queryCaseSensitive(h windows.Handle) bool {
	if procNtQueryInformationFile.Find() != nil {
		return false
	}
	var iosb windows.IO_STATUS_BLOCK
	var flags uint32
	r, _, _ := procNtQueryInformationFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&flags)), 4, fileCaseSensitiveInformation)
	return r == 0 && flags&fileCSFlagCaseSensitiveDir != 0
}

// queryObjectID returns the 16 byte object ID of an open file, or nil.
func queryObjectID(h windows.Handle) []byte {
	var buf [objectIDBufferSize]byte
	var n uint32
	if windows.DeviceIoControl(h, fsctlGetObjectID, nil, 0, &buf[0], uint32(len(buf)), &n, nil) != nil || n < 16 {
		return nil
	}
	id := append([]byte(nil), buf[:16]...)
	for _, b := range id {
		if b != 0 {
			// With the 48 bytes of extended information (birth volume and
			// object ID, domain ID) when any is set.
			for _, e := range buf[16:] {
				if e != 0 {
					return append(id, buf[16:]...)
				}
			}
			return id
		}
	}
	return nil
}

// queryReparseTag returns the reparse tag of an open file (0 if none).
func queryReparseTag(h windows.Handle) uint32 {
	var info struct{ FileAttributes, ReparseTag uint32 }
	if windows.GetFileInformationByHandleEx(h, 9 /* FileAttributeTagInfo */, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))) != nil {
		return 0
	}
	return info.ReparseTag
}

// shortNameOf returns the 8.3 name of a file or folder, "" if it has none.
func shortNameOf(path string) string {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	var fd windows.Win32finddata
	h, err := windows.FindFirstFile(p, &fd)
	if err != nil {
		return ""
	}
	_ = windows.FindClose(h)
	return windows.UTF16ToString(fd.AlternateFileName[:])
}

// hasShortName reports whether a long name can have a short name of its own:
// a name that already fits 8.3 (8 characters, a dot, 3 characters, no spaces)
// is its own short name.
func hasShortName(name string) bool {
	if len(name) > 12 || strings.ContainsAny(name, " +,;=[]") {
		return true
	}
	base, ext, dot := name, "", strings.LastIndexByte(name, '.')
	if dot >= 0 {
		base, ext = name[:dot], name[dot+1:]
	}
	return len(base) > 8 || len(ext) > 3 || strings.Contains(base, ".") || base == ""
}

// detailsProbe is what the collector reads of a file beyond the basics.
type detailsProbe struct {
	short    string
	caseSens bool
	objectID []byte
	tag      uint32
}

// shortNameGuard stops looking for short names on a volume that has none
// (8.3 creation switched off): after many names that must have had one and
// did not, it gives up.
type shortNameGuard struct {
	misses atomic.Int64
	hits   atomic.Int64
}

func (g *shortNameGuard) worth() bool {
	return g.hits.Load() > 0 || g.misses.Load() < 200
}

func (g *shortNameGuard) note(found bool) {
	if found {
		g.hits.Add(1)
	} else {
		g.misses.Add(1)
	}
}

// ---- restore ----

func applyShortName(path, short string) error {
	if err := procSetFileShortNameW.Find(); err != nil {
		return err
	}
	restorePrivileges()
	p, err := windows.UTF16PtrFromString(OSPath(path))
	if err != nil {
		return err
	}
	s, err := windows.UTF16PtrFromString(short)
	if err != nil {
		return err
	}
	// Most restored files get the same short name back by themselves: read
	// it before opening the file for the change (an open with DELETE access
	// for each of millions of files, issue #180).
	if shortNameOf(OSPath(path)) == short {
		return nil
	}
	h, err := windows.CreateFile(p, windows.DELETE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	r, _, e := procSetFileShortNameW.Call(uintptr(h), uintptr(unsafe.Pointer(s)))
	if r == 0 {
		return e
	}
	return nil
}

func applyObjectID(path string, id []byte) error {
	if len(id) != 16 && len(id) != objectIDBufferSize {
		return errors.New("object ID is not 16 or 64 bytes")
	}
	restorePrivileges()
	p, err := windows.UTF16PtrFromString(OSPath(path))
	if err != nil {
		return err
	}
	// Setting an ID needs write access to the file (the Restore privilege
	// lets a backup-semantics open past a read-only file's own permissions).
	h, err := windows.CreateFile(p, windows.FILE_WRITE_DATA|windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if cur := queryObjectID(h); cur != nil {
		if string(cur[:16]) == string(id[:16]) {
			return nil
		}
		return errors.New("the file already has another object ID")
	}
	var buf [objectIDBufferSize]byte
	copy(buf[:], id)
	var n uint32
	err = windows.DeviceIoControl(h, fsctlSetObjectID, &buf[0], uint32(len(buf)), nil, 0, &n, nil)
	if errors.Is(err, windows.Errno(52)) { // ERROR_DUP_NAME: another file here has it
		return errors.New("the object ID is already in use on this volume")
	}
	return err
}

// setCaseSensitive sets or clears the case-sensitive flag of a folder, which
// Windows allows only on an empty one.
func setCaseSensitive(osp string, on bool) error {
	if err := procNtSetInformationFile.Find(); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(osp)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES|0x2 /* FILE_ADD_FILE */ |windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if queryCaseSensitive(h) == on {
		return nil
	}
	var flags uint32
	if on {
		flags = fileCSFlagCaseSensitiveDir
	}
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := procNtSetInformationFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&flags)), 4, fileCaseSensitiveInformation)
	if r != 0 {
		return windows.NTStatus(r)
	}
	return nil
}

// DirInitFor returns the lookup SetDirInit takes: it puts a restored folder's
// case-sensitive flag back right after the folder is made, before anything is
// created in it (Windows allows the change only on an empty folder). It is nil
// when the backup has no case-sensitive folder.
func DirInitFor(meta *BackupFileMeta) func(archivePath, osPath string) string {
	if meta == nil {
		return nil
	}
	cs := map[string]bool{}
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		if e.IsDir && e.CaseSensitive {
			cs[e.Path] = true
		}
		return true
	})
	if len(cs) == 0 {
		return nil
	}
	return func(archivePath, osp string) string {
		if err := setCaseSensitive(osp, cs[archivePath]); err != nil {
			if cs[archivePath] {
				return fmt.Sprintf("the folder was case sensitive and is not here: %v", err)
			}
			return "" // a folder that was not case sensitive inside one that is, and stayed so
		}
		return ""
	}
}

// encryptDir marks a folder encrypted (EFS), so files made in it later are.
func encryptDir(path string) error {
	if err := procEncryptFileW.Find(); err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(OSPath(path))
	if err != nil {
		return err
	}
	r, _, e := procEncryptFileW.Call(uintptr(unsafe.Pointer(p)))
	if r == 0 {
		return e
	}
	return nil
}

// applyDetails puts back, in the first pass and before the attributes (a
// read-only or system folder could not be changed after them), the details of
// one file or folder that need the file in place: the short name, the object
// ID and a folder's encrypted flag. Counts and failures go to res; the first
// failure of each kind is kept for the summary line.
func applyDetails(it FileMetaItem, opt FileMetaApplyOptions, res *FileMetaApplyResult) {
	if !opt.Attrs || it.IsLink() {
		return
	}
	e := it.Entry
	top := it.File.ArchivePath == ArchiveTopPath
	restorePrivileges()
	if e.ShortName != "" && !top {
		if err := applyShortName(it.Path, e.ShortName); err != nil {
			res.ShortNamesFailed++
			if res.ShortNameErr == "" {
				res.ShortNameErr = it.Path + ": " + err.Error()
			}
		} else {
			res.ShortNames++
		}
	}
	if len(e.ObjectID) > 0 && !top {
		if err := applyObjectID(it.Path, e.ObjectID); err != nil {
			res.ObjectIDsFailed++
			if res.ObjectIDErr == "" {
				res.ObjectIDErr = it.Path + ": " + err.Error()
			}
		} else {
			res.ObjectIDs++
		}
	}
	if e.IsDir && e.Attrs&attrEncrypted != 0 && e.Attrs&attrCompressed == 0 {
		if err := encryptDir(it.Path); err != nil {
			res.EncryptedDirsFailed++
			if res.EncryptedDirErr == "" {
				res.EncryptedDirErr = it.Path + ": " + err.Error()
			}
		} else {
			res.EncryptedDirs++
		}
	}
}

// settableAttrs are the attributes SetFileAttributes puts back: read-only,
// hidden, system, archive, temporary, offline, not content indexed, and the
// pinned and unpinned state of a cloud (OneDrive) file. Not the bits that say
// how NTFS stored the file, nor the recall bits.
func settableAttrs(attrs uint32) uint32 {
	a := attrs & (0x1 | 0x2 | 0x4 | 0x20 | 0x100 | 0x1000 | 0x2000 | attrPinned | attrUnpinned)
	if a&attrPinned != 0 && a&attrUnpinned != 0 {
		a &^= attrUnpinned
	}
	return a
}
