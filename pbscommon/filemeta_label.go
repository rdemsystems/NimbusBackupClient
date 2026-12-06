package pbscommon

import "strings"

// splitSACL splits the SACL part of a Windows SDDL string into the mandatory
// integrity label entries ("S:(ML;;NW;;;LW)") and the audit and alarm entries
// (with the SACL's flags), each as an SDDL string of its own. Windows reads and
// writes the label apart from the audit entries (LABEL_SECURITY_INFORMATION
// and SACL_SECURITY_INFORMATION), so a restore puts each back on its own.
//
// label is "" when there is no label. audit is "" when there are no audit
// entries and the audit list is not marked protected from inheritance (a bare
// "S:AI" says nothing to put back).
func splitSACL(sddl string) (label, audit string) {
	i := strings.Index(sddl, "S:")
	if i < 0 {
		return "", ""
	}
	s := sddl[i+2:]
	// The flags (P, AI, AR, NO_ACCESS_CONTROL) come before the first entry.
	j := strings.IndexByte(s, '(')
	flags := s
	if j >= 0 {
		flags = s[:j]
	}
	var lab, aud strings.Builder
	depth, start := 0, -1
	for k := len(flags); k < len(s); k++ {
		switch s[k] {
		case '(':
			if depth == 0 {
				start = k
			}
			depth++
		case ')':
			depth--
			if depth == 0 && start >= 0 {
				ace := s[start : k+1]
				if strings.HasPrefix(ace, "(ML;") {
					lab.WriteString(ace)
				} else {
					aud.WriteString(ace)
				}
				start = -1
			}
		}
	}
	if lab.Len() > 0 {
		label = "S:" + lab.String()
	}
	if aud.Len() > 0 || strings.HasPrefix(flags, "P") {
		audit = "S:" + flags + aud.String()
	}
	return label, audit
}
