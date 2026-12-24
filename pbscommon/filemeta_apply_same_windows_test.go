//go:build windows

package pbscommon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"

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

// The one open of probeEntry: its attributes, links seen as reparse points,
// and owner, group and access list taken as recorded only where the look by
// path (securityAsRecorded) takes them so too, over files and folders with
// inherited, own, protected and old style lists and another owner, each
// compared with every other one's record.
func TestProbeEntryAgreesWithTheLookByPath(t *testing.T) {
	needPermissions(t)
	restorePrivileges()
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	setDACL := func(p, s string, si windows.SECURITY_INFORMATION) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString(s)
		must(err)
		dacl, _, err := sd.DACL()
		must(err)
		must(windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|si, nil, nil, dacl, nil))
	}
	old := filepath.Join(dir, "old")
	must(os.Mkdir(old, 0o755))
	sd, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)")
	must(err)
	op, err := windows.UTF16PtrFromString(old)
	must(err)
	set := windows.NewLazySystemDLL("advapi32.dll").NewProc("SetFileSecurityW")
	if r, _, err := set.Call(uintptr(unsafe.Pointer(op)), uintptr(windows.DACL_SECURITY_INFORMATION), uintptr(unsafe.Pointer(sd))); r == 0 {
		t.Fatal(err)
	}
	var paths []string
	file := func(p string) string {
		t.Helper()
		must(os.WriteFile(p, []byte("x"), 0o644))
		paths = append(paths, p)
		return p
	}
	file(filepath.Join(dir, "inherited.txt"))
	setDACL(file(filepath.Join(dir, "own.txt")), "D:(A;;FR;;;WD)", windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	setDACL(file(filepath.Join(dir, "protected.txt")), "D:P(A;;FA;;;BA)(A;;FA;;;SY)", windows.PROTECTED_DACL_SECURITY_INFORMATION)
	other := file(filepath.Join(dir, "other owner.txt"))
	if users, err := windows.StringToSid("S-1-5-32-545"); err == nil {
		if err := windows.SetNamedSecurityInfo(other, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, users, nil, nil, nil); err != nil {
			t.Logf("owner not changed: %v", err)
		}
	}
	file(filepath.Join(old, "in old.txt"))
	sub := filepath.Join(dir, "sub")
	must(os.Mkdir(sub, 0o755))
	paths = append(paths, sub, old)
	ro := file(filepath.Join(dir, "read only.txt"))
	rp, err := windows.UTF16PtrFromString(ro)
	must(err)
	must(windows.SetFileAttributes(rp, windows.FILE_ATTRIBUTE_READONLY|windows.FILE_ATTRIBUTE_HIDDEN))

	// Every record a backup could have made of these, read as it reads them.
	var records []string
	for _, p := range paths {
		h, err := openMetaHandle(p, false)
		must(err)
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|labelSecurityInformation)
		windows.CloseHandle(h)
		must(err)
		records = append(records, sd.String())
	}
	records = append(records, records[0]+"S:(ML;;NW;;;LW)", "D:(A;;FA;;;WD)", "")
	for i, p := range paths {
		for j, r := range records {
			pr := probeEntry(APIPath(p), r)
			if pr == nil {
				t.Fatalf("%s did not open", p)
			}
			byPath := securityAsRecorded(p, r)
			if pr.securityAsRecorded() && !byPath {
				t.Errorf("%s: taken as recorded by the probe only: %s", p, r)
			}
			if i == j && !byPath {
				t.Errorf("%s: its own record not taken as recorded: %s", p, r)
			}
			if i == j && strings.Contains(r, "AI(") && !pr.securityAsRecorded() {
				// The usual case: the probe alone decides it.
				t.Errorf("%s: its own record not taken as recorded by the probe: %s", p, r)
			}
		}
		fi, err := os.Lstat(p)
		must(err)
		want := fi.Sys().(*syscall.Win32FileAttributeData).FileAttributes
		if pr := probeEntry(APIPath(p), ""); pr == nil || pr.attrs != want || pr.securityAsRecorded() {
			t.Errorf("%s: probe without a record %+v, attributes %#x", p, pr, want)
		}
	}
	if pr := probeEntry(APIPath(filepath.Join(dir, "missing")), records[0]); pr != nil {
		t.Errorf("a missing file probed: %+v", pr)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(paths[0], link); err != nil {
		t.Logf("no link tried: %v", err)
		return
	}
	pr := probeEntry(APIPath(link), records[0])
	if pr == nil || pr.attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 || pr.securityAsRecorded() {
		t.Errorf("link probed as %+v", pr)
	}
}

// needPermissions skips a test where files have none (FAT32, exFAT).
func needPermissions(t *testing.T) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(filepath.VolumeName(t.TempDir()) + `\`)
	if err != nil {
		t.Fatal(err)
	}
	var flags uint32
	if err := windows.GetVolumeInformation(p, nil, 0, nil, nil, &flags, nil, 0); err == nil && flags&windows.FILE_PERSISTENT_ACLS == 0 {
		t.Skip("files have no permissions on this volume")
	}
}

// A folder whose entries do not say whether they were inherited, as older
// programs made them, and what is made inside it: as a backup records them,
// with the Security privilege or without it, they are as recorded too. Some
// builds of Windows describe them differently when asked for the label.
func TestSecurityAsRecordedOldStyleEntries(t *testing.T) {
	needPermissions(t)
	dir := filepath.Join(t.TempDir(), "old")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	// SetFileSecurity stores the list as it is; SetNamedSecurityInfo would mark it.
	set := windows.NewLazySystemDLL("advapi32.dll").NewProc("SetFileSecurityW")
	if r, _, err := set.Call(uintptr(unsafe.Pointer(p)), uintptr(windows.DACL_SECURITY_INFORMATION), uintptr(unsafe.Pointer(sd))); r == 0 {
		t.Fatal(err)
	}
	sub, f := filepath.Join(dir, "sub"), filepath.Join(dir, "a.txt")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	// As a backup reads them (NTFSMetaCollector): through a handle, with the label,
	// and with the audit list when the privilege is held.
	record := func(p string, sacl bool) string {
		t.Helper()
		h, err := openMetaHandle(p, sacl)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		si := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | labelSecurityInformation)
		if sacl {
			si |= windows.SACL_SECURITY_INFORMATION
		}
		sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, si)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	for _, sacl := range []bool{false, true} {
		if sacl && !EnableSecurityPrivilege() {
			t.Log("no Security privilege: the record with the audit list not tried")
			continue
		}
		for _, p := range []string{dir, sub, f} {
			sddl := record(p, sacl)
			if strings.Contains(sddl, "AI(") {
				t.Fatalf("%s is not an old style list: %s", p, sddl)
			}
			before := securitySets.Load()
			if err := ApplySidecarSecurity(p, FileMetaEntry{SDDLIdx: 0}, []string{sddl}, FileMetaApplyOptions{ACLs: true}); err != nil {
				t.Fatal(err)
			}
			if n := securitySets.Load() - before; n != 0 {
				t.Fatalf("audit list %v: %s set %d times, though it was as recorded: %s", sacl, p, n, sddl)
			}
			if other := strings.Replace(sddl, "FA;;;WD", "FR;;;WD", 1); other == sddl || securityAsRecorded(p, other) {
				t.Errorf("another access list taken as recorded: %s", other)
			}
		}
	}
}

// An old style list is put back as it was stored, on a file, a folder and a
// link, in a folder that passes on more access than it gave: nothing is added to
// it. A list of entries that were inherited is still inherited from there.
func TestOldStyleListGainsNothing(t *testing.T) {
	needPermissions(t)
	dir := t.TempDir()
	open, err := windows.SecurityDescriptorFromString("D:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := open.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	f, sub, link := filepath.Join(dir, "a.txt"), filepath.Join(dir, "sub"), filepath.Join(dir, "link")
	inside := filepath.Join(sub, "b.txt")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{f, inside} {
		if err := os.WriteFile(p, []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	paths := []string{f, sub}
	if err := os.Symlink(inside, link); err != nil {
		t.Logf("no link tried: %v", err)
	} else {
		paths = append(paths, link)
	}
	// The list as it is stored, of the link itself.
	get := windows.NewLazySystemDLL("advapi32.dll").NewProc("GetKernelObjectSecurity")
	stored := func(p string) string {
		t.Helper()
		h, err := OpenLinkHandle(p, windows.READ_CONTROL)
		if err != nil {
			t.Fatal(err)
		}
		defer windows.CloseHandle(h)
		buf := make([]uint64, 1024) // aligned for the descriptor
		var need uint32
		if r, _, err := get.Call(uintptr(h), uintptr(windows.DACL_SECURITY_INFORMATION), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*8), uintptr(unsafe.Pointer(&need))); r == 0 {
			t.Fatal(err)
		}
		return (*windows.SECURITY_DESCRIPTOR)(unsafe.Pointer(&buf[0])).String()
	}
	const list = "D:(A;;FA;;;SY)(A;;FA;;;BA)"
	before := stored(inside)
	for _, p := range paths {
		e := FileMetaEntry{SDDLIdx: 0}
		if err := ApplySidecarSecurity(p, e, []string{"O:BAG:BA" + list}, FileMetaApplyOptions{ACLs: true}); err != nil && !errors.Is(err, ErrFileMetaOwnerKept) {
			t.Fatal(err)
		}
		if got := stored(p); got != list {
			t.Errorf("%s: %s, recorded %s", p, got, list)
		}
	}
	if got := stored(inside); got != before {
		t.Errorf("the file inside the folder, and behind the link, changed from %s to %s", before, got)
	}
	if err := ApplySidecarSecurity(f, FileMetaEntry{SDDLIdx: 0}, []string{"O:BAG:BAD:AI(A;ID;FA;;;SY)(A;ID;FA;;;BA)"}, FileMetaApplyOptions{ACLs: true}); err != nil && !errors.Is(err, ErrFileMetaOwnerKept) {
		t.Fatal(err)
	}
	if got := stored(f); !strings.HasPrefix(got, "D:AI") || !strings.Contains(got, "(A;ID;FA;;;WD)") {
		t.Errorf("inherited entries do not come from the folder it is in: %s", got)
	}
}

// The attributes end as recorded whether or not they differed, in the first
// pass (ApplyFileAttributes) and in the second when the permissions are left
// as they are; a short name that is already right is left alone.
func TestAttributesSetOnlyWhenDifferent(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a long file name.txt")
	if err := os.WriteFile(f, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := windows.UTF16PtrFromString(f)
	if err != nil {
		t.Fatal(err)
	}
	attrs := func() uint32 {
		t.Helper()
		a, err := windows.GetFileAttributes(p)
		if err != nil {
			t.Fatal(err)
		}
		return settableAttrs(a)
	}
	const hidden, archive = 0x2, 0x20
	for _, want := range []uint32{hidden | archive, hidden | archive, archive, 0} {
		ApplyFileAttributes(f, want)
		if got := attrs(); got != settableAttrs(want) {
			t.Fatalf("attributes %#x after ApplyFileAttributes(%#x)", got, want)
		}
	}
	sd, err := windows.GetNamedSecurityInfo(f, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	sddls := []string{sd.String()}
	opt := FileMetaApplyOptions{ACLs: true, Attrs: true}
	for _, want := range []uint32{hidden | archive, archive, archive} {
		before := securitySets.Load()
		if err := ApplySidecarSecurity(f, FileMetaEntry{SDDLIdx: 0, Attrs: want}, sddls, opt); err != nil && !errors.Is(err, ErrFileMetaOwnerKept) {
			t.Fatal(err)
		}
		if got := attrs(); got != want || securitySets.Load() != before {
			t.Fatalf("attributes %#x (want %#x), %d descriptors set", got, want, securitySets.Load()-before)
		}
	}
	if short := shortNameOf(f); short != "" {
		if err := applyShortName(f, short); err != nil {
			t.Fatalf("the short name it has: %v", err)
		}
	}
}
