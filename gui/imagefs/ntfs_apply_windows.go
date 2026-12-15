//go:build windows

package imagefs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The Windows side of Restorer: what is written to the restored files.

const (
	fsctlSetCompression = 0x9C040
	fsctlSetSparse      = 0x900C4
	fsctlGetReparse     = 0x900A8
	fsctlSetReparse     = 0x900A4

	symbolicLinkFlagDirectory               = 0x1
	symbolicLinkFlagAllowUnprivilegedCreate = 0x2

	shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
)

var (
	modntdll        = windows.NewLazySystemDLL("ntdll.dll")
	procNtSetEaFile = modntdll.NewProc("NtSetEaFile")
	procAdjustPrivs = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")
)

// restorePrivileges switches on, once per process, the privileges that let an
// elevated restore put back any recorded owner (SeRestorePrivilege) and take
// over files it does not own (SeTakeOwnershipPrivilege). Windows holds them
// disabled even for an administrator; without them SetNamedSecurityInfo refuses
// an owner other than the restoring account or its groups.
var restorePrivileges = sync.OnceFunc(func() {
	var token windows.Token
	if windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token) != nil {
		return
	}
	defer token.Close()
	for _, name := range []string{"SeRestorePrivilege", "SeTakeOwnershipPrivilege"} {
		var luid windows.LUID
		if windows.LookupPrivilegeValue(nil, windows.StringToUTF16Ptr(name), &luid) != nil {
			continue
		}
		tp := windows.Tokenprivileges{PrivilegeCount: 1}
		tp.Privileges[0] = windows.LUIDAndAttributes{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED}
		// Called directly: the x/sys wrapper drops ERROR_NOT_ALL_ASSIGNED, and
		// a privilege the token does not hold is simply not enabled.
		_, _, _ = procAdjustPrivs.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&tp)), uintptr(unsafe.Sizeof(tp)), 0, 0)
	}
})

// openOwn opens the file, folder or link at path itself (never a link's
// target) with the given access.
func openOwn(path string, access uint32) (windows.Handle, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(p, access, shareAll, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
}

func osSetCompression(f *os.File) error {
	format := uint16(1) // COMPRESSION_FORMAT_DEFAULT
	var n uint32
	return windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetCompression, (*byte)(unsafe.Pointer(&format)), 2, nil, 0, &n, nil)
}

func osSetSparse(f *os.File) error {
	var n uint32
	return windows.DeviceIoControl(windows.Handle(f.Fd()), fsctlSetSparse, nil, 0, nil, 0, &n, nil)
}

// osSetDirCompression marks a folder compressed, so what is made in it later
// starts compressed.
func osSetDirCompression(path string) error {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, shareAll, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	format := uint16(1)
	var n uint32
	return windows.DeviceIoControl(h, fsctlSetCompression, (*byte)(unsafe.Pointer(&format)), 2, nil, 0, &n, nil)
}

// osSetAttrs sets the file attributes of path itself. Zero means the
// attribute NORMAL (none set), which clears the ones a new file starts with.
func osSetAttrs(path string, attrs uint32) error {
	h, err := openOwn(path, windows.FILE_WRITE_ATTRIBUTES|windows.FILE_READ_ATTRIBUTES)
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
	bi.FileAttributes = attrs
	if attrs == 0 {
		bi.FileAttributes = windows.FILE_ATTRIBUTE_NORMAL
	}
	return windows.SetFileInformationByHandle(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&bi)), uint32(unsafe.Sizeof(bi)))
}

// osSetTimes sets the creation and the modification time of path itself
// (FILETIMEs; 0 leaves that one as it is).
func osSetTimes(path string, created, mtime int64) error {
	if created <= 0 && mtime <= 0 {
		return nil
	}
	h, err := openOwn(path, windows.FILE_WRITE_ATTRIBUTES)
	if err != nil {
		return fmt.Errorf("open for times: %w", err)
	}
	defer windows.CloseHandle(h)
	var c, m *windows.Filetime
	if created > 0 {
		c = &windows.Filetime{LowDateTime: uint32(created), HighDateTime: uint32(created >> 32)}
	}
	if mtime > 0 {
		m = &windows.Filetime{LowDateTime: uint32(mtime), HighDateTime: uint32(mtime >> 32)}
	}
	if err := windows.SetFileTime(h, c, nil, m); err != nil {
		return fmt.Errorf("SetFileTime: %w", err)
	}
	return nil
}

// osWriteStream writes one alternate data stream of dest.
func osWriteStream(dest, name string, src io.Reader, buf []byte) error {
	p, err := windows.UTF16PtrFromString(APIPath(OSPath(dest) + ":" + name))
	if err != nil {
		return err
	}
	// BACKUP_SEMANTICS: a folder can have streams too.
	h, err := windows.CreateFile(p, windows.GENERIC_WRITE, shareAll, nil, windows.CREATE_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	out := os.NewFile(uintptr(h), dest+":"+name)
	_, cerr := io.CopyBuffer(out, src, buf)
	if err := out.Close(); cerr == nil {
		cerr = err
	}
	return cerr
}

// osSetEAs writes extended attributes with NtSetEaFile.
func osSetEAs(path string, eas []EA) error {
	if err := procNtSetEaFile.Find(); err != nil {
		return err
	}
	built := buildEABuffer(eas)
	if len(built) == 0 {
		return nil
	}
	// The structures hold 64-bit fields: Windows fails an unaligned buffer.
	buf := alignedBuffer(len(built))
	copy(buf, built)
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_EA|windows.SYNCHRONIZE, shareAll, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var iosb windows.IO_STATUS_BLOCK
	r, _, _ := procNtSetEaFile.Call(uintptr(h), uintptr(unsafe.Pointer(&iosb)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r != 0 {
		return windows.NTStatus(r)
	}
	return nil
}

func alignedBuffer(n int) []byte {
	words := make([]uint64, (n+7)/8)
	return unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), n)[:n:n]
}

// buildEABuffer lays out FILE_FULL_EA_INFORMATION entries, each aligned to 4
// bytes, the last with NextEntryOffset 0. Names over 255 bytes and values over
// 65535 bytes cannot be expressed and are left out.
func buildEABuffer(eas []EA) []byte {
	var out []byte
	last := -1
	for _, e := range eas {
		if len(e.Name) == 0 || len(e.Name) > 255 || len(e.Value) > 0xFFFF {
			continue
		}
		if last >= 0 {
			for len(out)%4 != 0 {
				out = append(out, 0)
			}
			binary.LittleEndian.PutUint32(out[last:], uint32(len(out)-last))
		}
		last = len(out)
		hdr := make([]byte, 8)
		hdr[4] = e.Flags
		hdr[5] = byte(len(e.Name))
		binary.LittleEndian.PutUint16(hdr[6:], uint16(len(e.Value)))
		out = append(out, hdr...)
		out = append(out, e.Name...)
		out = append(out, 0)
		out = append(out, e.Value...)
	}
	return out
}

// osSetSecurity puts the security descriptor sd (self-relative, from
// $Secure) on dest: owner and group with c.Owners, the DACL with c.ACLs.
// isLink: on the link itself, not its target.
func osSetSecurity(dest string, sd []byte, c MetaChoices, isLink bool) (applied, ownerKept bool, err error) {
	// A copy, so the descriptor sits in memory Windows may align as it likes.
	buf := alignedBuffer(len(sd))
	copy(buf, sd)
	d := (*windows.SECURITY_DESCRIPTOR)(unsafe.Pointer(&buf[0]))
	if !d.IsValid() {
		return false, false, errors.New("the security descriptor in the disk image is not valid")
	}
	var si windows.SECURITY_INFORMATION
	var owner, group *windows.SID
	var dacl *windows.ACL
	asStored := false
	if c.Owners {
		if o, _, err := d.Owner(); err == nil && o != nil {
			owner, si = o, si|windows.OWNER_SECURITY_INFORMATION
		}
		if g, _, err := d.Group(); err == nil && g != nil {
			group, si = g, si|windows.GROUP_SECURITY_INFORMATION
		}
	}
	if c.ACLs {
		if a, _, err := d.DACL(); err == nil && a != nil {
			dacl, si = a, si|windows.DACL_SECURITY_INFORMATION
			if control, _, err := d.Control(); err == nil && control&windows.SE_DACL_PROTECTED != 0 {
				// A DACL that did not inherit at the source must not start
				// inheriting here.
				si |= windows.PROTECTED_DACL_SECURITY_INFORMATION
			}
			asStored = oldStyleList(sd)
		}
	}
	if si == 0 {
		return false, false, nil
	}
	restorePrivileges()
	set := func(si windows.SECURITY_INFORMATION, o *windows.SID) (serr error) {
		dacl := dacl
		if asStored {
			// SetNamedSecurityInfo would add what the folder above passes on
			// here to the recorded entries: more access than the file had. The
			// handle is opened first, as the owner set next may take away the
			// right to change the list.
			h, err := openOwn(dest, windows.READ_CONTROL|windows.WRITE_DAC)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(h)
			defer func() {
				if serr == nil {
					serr = windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, d)
				}
			}()
			if si &^= windows.DACL_SECURITY_INFORMATION; si == 0 {
				return nil
			}
			dacl = nil
		}
		if isLink {
			access := uint32(windows.READ_CONTROL | windows.WRITE_DAC)
			if si&(windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION) != 0 {
				access |= windows.WRITE_OWNER
			}
			h, err := openOwn(dest, access)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(h)
			return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, si, o, group, dacl, nil)
		}
		return windows.SetNamedSecurityInfo(APIPath(dest), windows.SE_FILE_OBJECT, si, o, group, dacl, nil)
	}
	err = set(si, owner)
	if err != nil && si&windows.OWNER_SECURITY_INFORMATION != 0 &&
		(errors.Is(err, windows.ERROR_INVALID_OWNER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)) {
		// The recorded owner cannot be set here. Put the rest back anyway and
		// leave the owner as the restoring account.
		if si&^windows.OWNER_SECURITY_INFORMATION != 0 {
			if err2 := set(si&^windows.OWNER_SECURITY_INFORMATION, nil); err2 == nil {
				return true, true, nil
			}
		}
	}
	runtime.KeepAlive(buf)
	if err != nil {
		return false, false, fmt.Errorf("SetNamedSecurityInfo: %w", err)
	}
	return true, false, nil
}

// oldStyleList reports whether the access list of a self-relative security
// descriptor says nothing about inheritance: not protected, not marked as
// inheriting and no entry marked as inherited, as older programs stored them.
// Such a list is all the access there is (pbscommon.oldStyleDACL).
func oldStyleList(sd []byte) bool {
	const inheritance = windows.SE_DACL_PROTECTED | windows.SE_DACL_AUTO_INHERITED | windows.SE_DACL_AUTO_INHERIT_REQ
	if len(sd) < 20 || binary.LittleEndian.Uint16(sd[2:])&uint16(inheritance) != 0 {
		return false
	}
	at := uint64(binary.LittleEndian.Uint32(sd[16:]))
	if at == 0 || at+8 > uint64(len(sd)) {
		return false
	}
	acl := sd[at:]
	entries, p := binary.LittleEndian.Uint16(acl[4:]), 8
	for ; entries > 0; entries-- {
		if p+4 > len(acl) || acl[p+1]&windows.INHERITED_ACE != 0 {
			return false
		}
		size := int(binary.LittleEndian.Uint16(acl[p+2:]))
		if size < 4 {
			return false
		}
		p += size
	}
	return p <= len(acl)
}

// osMakeLink makes the symbolic link or junction of e at dest: a junction as a
// folder with a mount point reparse point, a symbolic link with
// CreateSymbolicLink, then given the recorded names exactly.
func osMakeLink(dest string, e Entry, lk NTFSLink) (reason string, expected bool) {
	dest = OSPath(dest) // a name ending in a dot or space needs the \\?\ form
	if lk.Junction {
		if err := os.Mkdir(dest, 0o755); err != nil {
			return err.Error(), false
		}
		if err := setReparseRaw(dest, e.Reparse); err != nil {
			_ = os.Remove(dest)
			return fmt.Sprintf("junction not made: %v", err), false
		}
		return "", false
	}
	target := lk.Target()
	flags := uint32(symbolicLinkFlagAllowUnprivilegedCreate)
	if e.IsDir {
		flags |= symbolicLinkFlagDirectory
	}
	p, err := windows.UTF16PtrFromString(APIPath(dest))
	if err != nil {
		return err.Error(), false
	}
	t, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err.Error(), false
	}
	err = windows.CreateSymbolicLink(p, t, flags)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		// Windows before 10 1703 does not know the unprivileged flag.
		err = windows.CreateSymbolicLink(p, t, flags&^symbolicLinkFlagAllowUnprivilegedCreate)
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD) {
			return "symbolic link not made: Windows allows it only to administrators, or with Developer Mode on", true
		}
		return fmt.Sprintf("link: %v", err), false
	}
	// CreateSymbolicLink sets its own substitute name (\??\C:\x for C:\x).
	// When the recorded one differs, put the recorded names on as they were.
	// Best effort: the link already works.
	if got, err := getReparseRaw(dest); err == nil && !bytes.Equal(got, e.Reparse) {
		_ = setReparseRaw(dest, e.Reparse)
	}
	return "", false
}

func windowsAttrs(path string) (uint32, error) {
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return 0, err
	}
	return windows.GetFileAttributes(p)
}

func setReparseRaw(path string, data []byte) error {
	h, err := openOwn(path, windows.GENERIC_WRITE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlSetReparse, &data[0], uint32(len(data)), nil, 0, &n, nil); err != nil {
		return fmt.Errorf("set reparse point: %w", err)
	}
	return nil
}

func getReparseRaw(path string) ([]byte, error) {
	h, err := openOwn(path, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(h)
	buf := make([]byte, 16*1024)
	var n uint32
	if err := windows.DeviceIoControl(h, fsctlGetReparse, nil, 0, &buf[0], uint32(len(buf)), &n, nil); err != nil {
		return nil, err
	}
	return buf[:n], nil
}
