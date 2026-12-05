package pbscommon

import (
	"reflect"
	"testing"
)

func TestSDDLAccounts(t *testing.T) {
	sddls := []string{
		"O:S-1-5-21-111-222-333-1001G:S-1-5-21-111-222-333-513D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;S-1-5-21-111-222-333-1001)",
		"O:BAG:SYD:(A;;0x1200a9;;;BU)(A;;FA;;;S-1-12-1-10-20-30-40)(A;;FA;;;S-1-5-32-544)",
		"O:s-1-5-21-111-222-333-1001",
	}
	got := sddlAccounts(sddls)
	want := []string{"S-1-12-1-10-20-30-40", "S-1-5-21-111-222-333-1001", "S-1-5-21-111-222-333-513"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestCheckSIDs(t *testing.T) {
	sids := []string{"S-1-5-21-1-2-3-500", "S-1-5-21-9-9-9-1001", "S-1-5-21-9-9-9-1002"}
	knowsOnly500 := func(s string) bool { return s == "S-1-5-21-1-2-3-500" }
	c := checkSIDs(sids, knowsOnly500)
	if !c.Different || c.UnknownCount != 2 || len(c.Unknown) != 2 || c.Reason == "" {
		t.Fatalf("two unknown: %+v", c)
	}
	if c := checkSIDs(sids, func(string) bool { return true }); c.Different || c.UnknownCount != 0 {
		t.Fatalf("all known: %+v", c)
	}
	if c := checkSIDs(sids, nil); c.Different {
		t.Fatalf("no lookup off Windows: %+v", c)
	}
	many := make([]string, 12)
	for i := range many {
		many[i] = "S-1-5-21-7-7-7-" + string(rune('a'+i))
	}
	if c := checkSIDs(many, func(string) bool { return false }); c.UnknownCount != 12 || len(c.Unknown) != maxUnknownShown {
		t.Fatalf("listed %d of %d", len(c.Unknown), c.UnknownCount)
	}
}

func TestCheckMachine(t *testing.T) {
	cases := []struct {
		name                       string
		bID, bHost, lID, lHost     string
		different                  bool
	}{
		{"same id", "aa", "pc1", "aa", "pc2", false},
		{"other id", "aa", "pc1", "bb", "pc1", true},
		{"old backup same name", "", "PC1.lan", "bb", "pc1", false},
		{"old backup other name", "", "pc1", "bb", "pc2", true},
		{"nothing known", "", "", "bb", "pc2", false},
	}
	for _, c := range cases {
		got := checkMachine(c.bID, c.bHost, c.lID, c.lHost)
		if got.Different != c.different || (got.Different && got.Reason == "") {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

func TestCheckACLAccountsNoMeta(t *testing.T) {
	if c := CheckACLAccounts(nil); c.Different {
		t.Fatalf("no details file: %+v", c)
	}
}

func TestMachineIDStable(t *testing.T) {
	if MachineID() != MachineID() {
		t.Fatal("MachineID changes between calls")
	}
	if id := MachineID(); id != "" && len(id) != 32 {
		t.Fatalf("MachineID %q is not 32 hex characters", id)
	}
}
