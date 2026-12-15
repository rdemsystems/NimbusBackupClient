package pbscommon

import (
	"testing"

	"golang.org/x/sys/windows"
)

// On a real Windows: the account running the test is known, a made-up
// local account is not, and built-in groups never count.
func TestCheckACLAccountsWindows(t *testing.T) {
	// Not GetCurrentProcessToken: Windows 7 does not know its pseudo-handle.
	tok, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	me := u.User.Sid.String()
	if !lookupSID(me) {
		t.Fatalf("the running account %s is not known", me)
	}
	ghost := "S-1-5-21-1111111111-2222222222-3333333333-4242"
	if lookupSID(ghost) {
		t.Fatalf("made-up account %s is known", ghost)
	}
	sddl := "O:" + me + "G:SYD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + ghost + ")(A;;0x1200a9;;;BU)"
	meta := &CombinedBackupFileMeta{Archives: map[string]*BackupFileMeta{"a": {SDDLs: []string{sddl}}}}
	c := CheckACLAccounts(meta)
	if !c.Different || c.UnknownCount != 1 || len(c.Unknown) != 1 || c.Unknown[0] != ghost {
		t.Fatalf("one unknown account: %+v", c)
	}
	known := "O:" + me + "G:SYD:(A;;FA;;;SY)(A;;FA;;;BA)"
	meta.Archives["a"].SDDLs = []string{known}
	if c := CheckACLAccounts(meta); c.Different {
		t.Fatalf("all known: %+v", c)
	}
	if MachineID() == "" {
		t.Fatal("no machine id on Windows")
	}
}
