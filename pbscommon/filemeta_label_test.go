package pbscommon

import (
	"strings"
	"testing"
)

// What a restore compares with a file's owner, group and access list to leave
// its permissions alone: those three of the record, and nothing when the
// record has an audit entry or a label (always put back) or lacks one of them.
func TestRecordedOGD(t *testing.T) {
	for _, c := range []struct {
		name, sddl, want string
		ok               bool
	}{
		{"inherited", "O:BAG:SYD:AI(A;ID;FA;;;SY)(A;ID;0x1200a9;;;BU)", "O:BAG:SYD:AI(A;ID;FA;;;SY)(A;ID;0x1200a9;;;BU)", true},
		{"protected", "O:S-1-5-21-1-2-3-1001G:DUD:PAI(A;;FA;;;BA)", "O:S-1-5-21-1-2-3-1001G:DUD:PAI(A;;FA;;;BA)", true},
		{"old style", "O:BAG:BAD:(A;OICI;FA;;;BA)", "O:BAG:BAD:(A;OICI;FA;;;BA)", true},
		{"empty audit list", "O:BAG:SYD:AI(A;ID;FA;;;SY)S:AI", "O:BAG:SYD:AI(A;ID;FA;;;SY)", true},
		{"protected empty audit list", "O:BAG:SYD:AI(A;ID;FA;;;SY)S:PAI", "", false},
		{"label", "O:BAG:SYD:AI(A;ID;FA;;;SY)S:(ML;;NW;;;LW)", "", false},
		{"audit entry", "O:BAG:SYD:AI(A;ID;FA;;;SY)S:AI(AU;SA;FA;;;WD)", "", false},
		{"S: in a condition", `O:BAG:SYD:(XA;;FX;;;WD;(@User.Team == "S:"))`, `O:BAG:SYD:(XA;;FX;;;WD;(@User.Team == "S:"))`, true},
		{"no owner", "G:SYD:AI(A;ID;FA;;;SY)", "", false},
		{"no group", "O:BAD:AI(A;ID;FA;;;SY)", "", false},
		{"no access list", "O:BAG:SY", "", false},
		{"empty", "", "", false},
	} {
		got, ok := recordedOGD(c.sddl)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: recordedOGD(%q) = %q, %v; want %q, %v", c.name, c.sddl, got, ok, c.want, c.ok)
		}
	}
}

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
		{"S: in a condition", `D:(XA;;FX;;;WD;(@User.Team == "OPS:PAI"))`, "", ""},
		{"S: in a condition, and a label", `D:(XA;;FX;;;WD;(@User.Team == "OPS:"))S:(ML;;NW;;;LW)`, "S:(ML;;NW;;;LW)", ""},
		{"bracket in a condition's text", `D:(XA;;FX;;;WD;(@User.Team == "a("))S:(ML;;NW;;;LW)(AU;SA;FA;;;WD)`, "S:(ML;;NW;;;LW)", "S:(AU;SA;FA;;;WD)"},
		{"closing bracket in a condition's text", `D:(XA;;FX;;;WD;(@User.Team == "a)S:PAI"))S:(ML;;NW;;;LW)`, "S:(ML;;NW;;;LW)", ""},
		{"conditional audit entry", `D:(A;;FA;;;BA)S:(XU;SA;FA;;;WD;(@User.Team == "(ML;"))(ML;;NW;;;HI)`, "S:(ML;;NW;;;HI)", `S:(XU;SA;FA;;;WD;(@User.Team == "(ML;"))`},
	} {
		label, audit := splitSACL(c.sddl)
		if label != c.label || audit != c.audit {
			t.Errorf("%s: label %q audit %q, want label %q audit %q", c.name, label, audit, c.label, c.audit)
		}
	}
}

func TestOldStyleDACL(t *testing.T) {
	for sddl, want := range map[string]bool{
		"O:BAG:BAD:(A;;FA;;;SY)(A;OICI;FA;;;BA)":       true,
		"O:BAG:BAD:(A;OICIIO;FA;;;SY)S:AI":             true,
		"O:BAG:BAD:(A;;FA;;;SY)S:(ML;;NW;;;LW)":        true,
		"O:BAG:BAD:":                                   true, // nobody has access
		"O:BAG:BAD:(A;OICIID;FA;;;SY)":                 false,
		"O:BAG:BAD:(A;;FA;;;SY)(A;ID;FA;;;BA)":         false,
		"O:BAG:BAD:AI(A;ID;FA;;;SY)":                   false,
		"O:BAG:BAD:AI(A;;FA;;;SY)":                     false,
		"O:BAG:BAD:P(A;;FA;;;SY)":                      false,
		"O:BAG:BAD:PAI(A;;FA;;;SY)":                    false,
		"O:BAG:BAD:NO_ACCESS_CONTROL":                  false, // everybody has
		"O:BAG:BA":                                     false,
		`D:(XA;;FX;;;WD;(@User.Team == "A;ID;B"))`:     true,
		`D:(XA;ID;FX;;;WD;(@User.Team == "OPS:"))S:AI`: false,

		`D:(XA;;FX;;;WD;(@User.Team == "("))(A;ID;FA;;;BA)`: false,
	} {
		if got := oldStyleDACL(sddl); got != want {
			t.Errorf("%s: %v, want %v", sddl, got, want)
		}
	}
}

func TestSpelledAs(t *testing.T) {
	for _, c := range []struct{ dir, onDisk, want string }{
		{`C:\dest\dir`, `\Device\HarddiskVolume3\dest\Dir`, `C:\dest\Dir`},
		{`C:\DEST\dir\sub`, `\Device\HarddiskVolume3\Dest\Dir\sub`, `C:\Dest\Dir\sub`},
		{`C:\ALONGF~1\sub`, `\Device\HarddiskVolume3\a long folder\Sub`, `C:\ALONGF~1\Sub`},
		{`\\srv\share\dir`, `\Device\Mup\srv\share\Dir`, `\\srv\share\Dir`},
		{`C:\dir`, "", `C:\dir`},
	} {
		if got := spelledAs(c.dir, c.onDisk); got != c.want {
			t.Errorf("%s on %s: %s, want %s", c.dir, c.onDisk, got, c.want)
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
