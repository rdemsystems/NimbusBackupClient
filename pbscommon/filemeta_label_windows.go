//go:build windows

package pbscommon

import (
	"os"

	"golang.org/x/sys/windows"
)

// The mandatory integrity label (Low, Medium, High) is read and written
// through LABEL_SECURITY_INFORMATION, apart from the audit entries
// (SACL_SECURITY_INFORMATION), although both live in the one SACL. Reading the
// label needs only READ_CONTROL (no privilege), so a backup always keeps it;
// putting it back needs WRITE_OWNER, and raising it above the restoring
// process's own level needs SeRelabelPrivilege. Audit entries need
// SeSecurityPrivilege both ways.
const labelSecurityInformation windows.SECURITY_INFORMATION = 0x00000010

// isLinkPath reports whether path is, itself, a symbolic link or junction (not
// what it points at): a restore must change a link's own permissions through
// a handle on the link, never by name, which follows it to the target.
func isLinkPath(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && isLinkEntry(path, fi)
}
