//go:build windows

package pbscommon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A file or folder that already has the recorded owner, group and access list
// is not set again (setting a folder's makes Windows go through everything
// inside it); one that differs is, and ends as recorded. A recorded audit
// entry or integrity label is always put back.
func TestSecurityAsRecordedSkipsTheSet(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	record := func(p string) string {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|labelSecurityInformation)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	sddls := []string{record(f), record(sub)}
	opt := FileMetaApplyOptions{ACLs: true}
	apply := func() int64 {
		t.Helper()
		before := securitySets.Load()
		for i, p := range []string{f, sub} {
			if err := ApplySidecarSecurity(p, FileMetaEntry{SDDLIdx: i}, sddls, opt); err != nil && !errors.Is(err, ErrFileMetaOwnerKept) {
				t.Fatal(err)
			}
		}
		return securitySets.Load() - before
	}
	if n := apply(); n != 0 {
		t.Fatalf("%d descriptors set, though both were as recorded (%s, %s)", n, sddls[0], sddls[1])
	}

	// An entry of its own on the file: put back as recorded, the folder left.
	extra, err := windows.SecurityDescriptorFromString("D:(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := extra.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(f, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	if securityAsRecorded(f, sddls[0]) {
		t.Fatal("a changed access list taken as recorded")
	}
	if n := apply(); n != 1 {
		t.Fatalf("%d descriptors set, want the file's only", n)
	}
	if !securityAsRecorded(f, sddls[0]) {
		t.Fatalf("the file is %s after the apply, recorded %s", record(f), sddls[0])
	}

	// A recorded label or audit entry is put back whatever is there; a bare
	// audit flag says nothing to put back.
	ogd := sddls[0]
	if i := strings.Index(ogd, "S:"); i >= 0 {
		if label, audit := splitSACL(ogd); label != "" || audit != "" {
			t.Skipf("the test file has a label or audit list of its own: %s", ogd)
		}
		ogd = ogd[:i]
	}
	for _, s := range []string{ogd + "S:(ML;;NW;;;LW)", ogd + "S:(AU;SA;FA;;;WD)"} {
		if securityAsRecorded(f, s) {
			t.Errorf("%s taken as recorded", s)
		}
	}
	for _, s := range []string{ogd, ogd + "S:AI"} {
		if !securityAsRecorded(f, s) {
			t.Errorf("%s not taken as recorded", s)
		}
	}
	if securityAsRecorded(f, "") || securityAsRecorded(f, "D:(A;;FA;;;WD)") {
		t.Error("an incomplete record taken as recorded")
	}
}
