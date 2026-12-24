package pbscommon

import "strings"

// sddlEntryEnd returns where the entry of an SDDL string that starts at i, an
// opening bracket, ends (the index after its closing bracket; the end of the
// string when it has none). The condition of a conditional entry has brackets
// of its own, and text in quotes that may hold any character.
func sddlEntryEnd(sddl string, i int) int {
	depth, quoted := 0, false
	for ; i < len(sddl); i++ {
		switch c := sddl[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return i
}

// recordedOGD is the owner, group and access list part of a recorded SDDL,
// the part a file already as recorded has (a restore then leaves its
// permissions alone). ok is false when the record has more that is always put
// back (audit entries, an integrity label) or lacks one of the three: then it
// is set in any case.
func recordedOGD(sddl string) (want string, ok bool) {
	want = sddl
	if i := saclStart(sddl); i >= 0 {
		if label, audit := splitSACL(sddl); label != "" || audit != "" {
			return "", false
		}
		want = sddl[:i]
	}
	if !strings.HasPrefix(want, "O:") || !strings.Contains(want, "G:") || !strings.Contains(want, "D:") {
		return "", false
	}
	return want, true
}

// saclStart returns where the SACL part ("S:") of an SDDL string starts, -1
// when it has none. An "S:" inside an entry is not it.
func saclStart(sddl string) int {
	for i := 0; i < len(sddl); {
		switch {
		case sddl[i] == '(':
			i = sddlEntryEnd(sddl, i)
		case strings.HasPrefix(sddl[i:], "S:"):
			return i
		default:
			i++
		}
	}
	return -1
}

// oldStyleDACL reports whether the access list of an SDDL string says nothing
// about inheritance: no flags (P, AI) and no entry marked as inherited (ID), as
// older programs stored them. Such a list is all the access there is: nothing
// comes from the folder above.
func oldStyleDACL(sddl string) bool {
	if i := saclStart(sddl); i >= 0 {
		sddl = sddl[:i]
	}
	i := strings.Index(sddl, "D:")
	if i < 0 {
		return false
	}
	for i += 2; i < len(sddl); {
		if sddl[i] != '(' {
			return false
		}
		// type;flags;...: the flags are pairs of letters.
		f := strings.SplitN(sddl[i+1:], ";", 3)
		if len(f) < 3 {
			return false
		}
		for j := 0; j+1 < len(f[1]); j += 2 {
			if f[1][j:j+2] == "ID" {
				return false
			}
		}
		i = sddlEntryEnd(sddl, i)
	}
	return true
}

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
	i := saclStart(sddl)
	if i < 0 {
		return "", ""
	}
	s := sddl[i+2:]
	// The flags (P, AI, AR, NO_ACCESS_CONTROL) come before the first entry.
	flags, _, _ := strings.Cut(s, "(")
	var lab, aud strings.Builder
	for k := len(flags); k < len(s); {
		if s[k] != '(' {
			k++
			continue
		}
		end := sddlEntryEnd(s, k)
		if ace := s[k:end]; strings.HasPrefix(ace, "(ML;") {
			lab.WriteString(ace)
		} else {
			aud.WriteString(ace)
		}
		k = end
	}
	if lab.Len() > 0 {
		label = "S:" + lab.String()
	}
	if aud.Len() > 0 || strings.HasPrefix(flags, "P") {
		audit = "S:" + flags + aud.String()
	}
	return label, audit
}
