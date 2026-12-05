package pbscommon

import (
	"strings"
)

// macOS details recorded in the metadata side-car (FileMetaEntry.MacACL).
// The helpers here have no system calls, so they build and are tested on
// every platform; the reading and applying is in filemeta_mac_darwin.go.

// HasMacACL reports whether text, in the form of acl_to_text(3), holds at
// least one entry (a bare "!#acl 1" header is an empty ACL).
func HasMacACL(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "!#acl") {
			return true
		}
	}
	return false
}

// MacOnlyDetails names what of entry only a restore on macOS puts back, for
// the note a restore on another system writes ("" when there is nothing).
func MacOnlyDetails(e FileMetaEntry) string {
	var parts []string
	if HasMacACL(e.MacACL) {
		parts = append(parts, "ACL")
	}
	return strings.Join(parts, ", ")
}
