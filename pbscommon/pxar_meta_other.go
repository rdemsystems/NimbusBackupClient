//go:build !unix

package pbscommon

import "os"

const posixFidelity = false

// entryMeta keeps the historic archive shape on Windows (and any other
// non-Unix system) for permissions and owner: fixed 0777 permissions and
// uid/gid 1000 (Windows has no POSIX modes or owners). The modification time
// is the full one the file system keeps (100 ns on NTFS), as the official
// format allows; archives made before this recorded whole seconds. A restore
// finds a Windows archive by its 0777 / 1000 / 1000 top folder
// (RecordsNoPermissions).
func entryMeta(info os.FileInfo, kind uint64) (mode uint64, uid, gid uint32, secs uint64, nanos uint32) {
	t := info.ModTime()
	return kind | 0o777, 1000, 1000, uint64(t.Unix()), uint32(t.Nanosecond())
}
