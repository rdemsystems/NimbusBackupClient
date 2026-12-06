package pbscommon

import (
	"strings"
	"testing"
)

// Windows reads and writes the integrity label apart from the audit entries,
// so a recorded SACL is split into the two before it is put back.
func TestSplitSACL(t *testing.T) {
	for _, c := range []struct {
		name, sddl, label, audit string
	}{
		{"none", "O:BAG:BAD:(A;;FA;;;BA)", "", ""},
		{"empty inherited audit list", "O:BAG:BAD:(A;;FA;;;BA)S:AI", "", ""},
		{"no access control marker", "O:BAD:(A;;FA;;;BA)S:AINO_ACCESS_CONTROL", "", ""},
		{"low label", "O:BAD:(A;;FA;;;BA)S:(ML;;NW;;;LW)", "S:(ML;;NW;;;LW)", ""},
		{"inheritable label", "D:(A;;FA;;;BA)S:AI(ML;OICI;NW;;;LW)", "S:(ML;OICI;NW;;;LW)", ""},
		{"audit only", "D:(A;;FA;;;BA)S:AI(AU;SA;FA;;;WD)", "", "S:AI(AU;SA;FA;;;WD)"},
		{"label and audit", "D:(A;;FA;;;BA)S:AI(ML;;NW;;;ME)(AU;SAFA;FA;;;BU)", "S:(ML;;NW;;;ME)", "S:AI(AU;SAFA;FA;;;BU)"},
		{"audit then label", "D:(A;;FA;;;BA)S:(AU;SA;FA;;;WD)(ML;;NW;;;HI)", "S:(ML;;NW;;;HI)", "S:(AU;SA;FA;;;WD)"},
		{"protected audit list, no entries", "D:(A;;FA;;;BA)S:PAI", "", "S:PAI"},
		{"no S section at all", "D:P(A;;FA;;;BA)", "", ""},
	} {
		label, audit := splitSACL(c.sddl)
		if label != c.label || audit != c.audit {
			t.Errorf("%s: label %q audit %q, want label %q audit %q", c.name, label, audit, c.label, c.audit)
		}
	}
}

func TestCaseDifference(t *testing.T) {
	for _, c := range []struct{ p, q, dir, a, b string }{
		{`C:\dest\cs\a.txt`, `C:\dest\cs\A.txt`, `C:\dest\cs`, "a.txt", "A.txt"},
		{`C:\dest\Dir\x.txt`, `C:\dest\dir\x.txt`, `C:\dest`, "Dir", "dir"},
		{`/dest/cs/readme`, `/dest/cs/README`, `/dest/cs`, "readme", "README"},
	} {
		dir, a, b := caseDifference(c.p, c.q)
		if dir != c.dir || a != c.a || b != c.b {
			t.Errorf("%s vs %s: %q %q %q, want %q %q %q", c.p, c.q, dir, a, b, c.dir, c.a, c.b)
		}
	}
}

func TestLabelDetailLines(t *testing.T) {
	r := FileMetaApplyResult{LabelApplied: 4, SACLApplied: 1}
	got := strings.Join(r.DetailLines(), "\n")
	if !strings.Contains(got, "Integrity labels (Low, Medium, High) put back on 4 files and folders") ||
		!strings.Contains(got, "Audit lists (SACL) put back on 1 files and folders") {
		t.Errorf("lines: %q", got)
	}
	r = FileMetaApplyResult{LabelFailed: 2, LabelErr: `C:\x: Access is denied.`}
	got = strings.Join(r.DetailLines(), "\n")
	if strings.Count(got, "\n") != 0 || !strings.Contains(got, "could not be put back on 2 files and folders (for example C:\\x: Access is denied.)") {
		t.Errorf("one line for all failed labels: %q", got)
	}
}
