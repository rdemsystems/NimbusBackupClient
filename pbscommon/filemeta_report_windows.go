//go:build windows

package pbscommon

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WindowsDetails lists, element by element, every NTFS detail a backup
// records for path: attributes (without the archive bit), creation and last
// access time, short name, object ID, case-sensitive flag, reparse tag, the
// security descriptor (with the audit list when the Security privilege is
// held), extended attribute names, and each alternate data stream with its
// size and a hash of its content. It reads the times before anything else, so
// the listing itself changes none. It is for tests and diagnostics: the listing
// of a file before a backup and after a restore is equal when nothing was lost.
func WindowsDetails(path string) map[string]string {
	out := map[string]string{}
	p := APIPath(path)
	sacl := EnableSecurityPrivilege()
	pp, err := windows.UTF16PtrFromString(p)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	// Times first, from the file's attributes (no content is read).
	var fa syscall.Win32FileAttributeData
	if err := windows.GetFileAttributesEx(pp, windows.GetFileExInfoStandard, (*byte)(unsafe.Pointer(&fa))); err != nil {
		out["error"] = err.Error()
		return out
	}
	ft := func(t syscall.Filetime) int64 { return int64(t.HighDateTime)<<32 | int64(t.LowDateTime) }
	out["attrs"] = fmt.Sprintf("%#x", fa.FileAttributes&^0x20)
	out["ctime"] = fmt.Sprint(ft(fa.CreationTime))
	out["atime"] = fmt.Sprint(ft(fa.LastAccessTime))
	isDir := fa.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	h, err := openMetaHandle(p, sacl)
	if err != nil && sacl {
		h, err = openMetaHandle(p, false)
		sacl = false
	}
	if err != nil {
		out["error"] = "open: " + err.Error()
		return out
	}
	defer windows.CloseHandle(h)
	out["short"] = shortNameOf(p)
	out["oid"] = hex.EncodeToString(queryObjectID(h))
	if isDir {
		out["casesens"] = fmt.Sprint(queryCaseSensitive(h))
	}
	if fa.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		out["tag"] = fmt.Sprintf("%#x", queryReparseTag(h))
	}
	si := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | labelSecurityInformation)
	if sacl {
		si |= windows.SACL_SECURITY_INFORMATION
	}
	if sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, si); err == nil && sd != nil {
		s := sd.String()
		out["sddl"] = s
		// The owner and group, and the audit list, apart from the access list
		// (whose inherited entries come from the folder a copy sits in).
		if i := strings.Index(s, "D:"); i > 0 {
			out["owner"] = s[:i]
		}
		if i := strings.LastIndex(s, "S:"); i >= 0 {
			out["sacl"] = s[i:]
		}
		// The integrity label apart from the audit entries (Windows reads and
		// writes them separately).
		label, audit := splitSACL(s)
		out["label"] = label
		out["audit"] = audit
	}
	var names []string
	for _, e := range queryEAs(h) {
		names = append(names, e.Name)
	}
	sort.Strings(names)
	out["eas"] = strings.Join(names, ",")
	var sl []string
	for _, s := range streamNames(h) {
		sum := "unreadable"
		if f, err := openPlain(p + ":" + s.name); err == nil {
			hh := sha256.New()
			if _, err := io.Copy(hh, f); err == nil {
				sum = hex.EncodeToString(hh.Sum(nil))[:16]
			}
			_ = f.Close()
		}
		sl = append(sl, fmt.Sprintf("%s:%d:%s", s.name, s.size, sum))
	}
	sort.Strings(sl)
	out["streams"] = strings.Join(sl, ",")
	return out
}
