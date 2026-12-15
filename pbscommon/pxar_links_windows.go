//go:build windows

package pbscommon

import (
	"os"

	"golang.org/x/sys/windows"
)

// recordsLinuxKinds: on Windows FIFOs, sockets and device nodes are skipped.
// Hard links are recorded (hardlinkKey below), as on Linux.
const recordsLinuxKinds = false

// devIno identifies a file across its names: the volume's serial number and
// the file's index on it.
type devIno struct{ dev, ino uint64 }

// hardlinkKey returns the file's volume and index when it has more than one
// name (NumberOfLinks > 1 from GetFileInformationByHandle), as the Linux
// client keys its HardLinkInfo by device and inode. A file whose handle cannot
// be opened is archived as a file of its own.
func hardlinkKey(path string, info os.FileInfo) (devIno, bool) {
	if !info.Mode().IsRegular() {
		return devIno{}, false
	}
	p, err := windows.UTF16PtrFromString(APIPath(path))
	if err != nil {
		return devIno{}, false
	}
	// Attributes only: no read access is needed, so a file that is locked or
	// that the account may not read still answers. OPEN_REPARSE_POINT keeps a
	// link from being followed (links are archived before this is reached).
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return devIno{}, false
	}
	defer windows.CloseHandle(h)
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil || fi.NumberOfLinks <= 1 {
		return devIno{}, false
	}
	return devIno{
		dev: uint64(fi.VolumeSerialNumber),
		ino: uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow),
	}, true
}

func deviceNumbers(info os.FileInfo) (major, minor uint64) { return 0, 0 }
