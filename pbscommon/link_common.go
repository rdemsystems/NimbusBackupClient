package pbscommon

import (
	"fmt"
	"strings"
)

// unixTargetOfWindowsLink turns the target of a link made on Windows into one
// for a Unix restore: a relative one gets forward slashes, an absolute one
// (C:\x, \\server\share) has no meaning here, so ok is false and reason says
// why it is left out.
func unixTargetOfWindowsLink(t string) (target string, ok bool, reason string) {
	if strings.HasPrefix(t, `\`) || (len(t) >= 2 && t[1] == ':' && isASCIILetter(t[0])) {
		return "", false, fmt.Sprintf("Windows link to %s, a Windows path, not made here", t)
	}
	return strings.ReplaceAll(t, `\`, "/"), true, ""
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
