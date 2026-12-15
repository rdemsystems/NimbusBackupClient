//go:build windows

package imagefs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sdBytes is the self-relative descriptor of an SDDL string, as $Secure keeps it.
func sdBytes(t *testing.T, sddl string) []byte {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte{}, unsafe.Slice((*byte)(unsafe.Pointer(sd)), sd.Length())...)
}

func TestOldStyleList(t *testing.T) {
	for sddl, want := range map[string]bool{
		"D:(A;;FA;;;SY)(A;;FA;;;BA)":               true,
		"O:BAG:BAD:(A;OICI;FA;;;SY)":               true,
		"D:":                                       true, // a list with nothing in it: nobody
		"D:AI(A;;FA;;;SY)":                         false,
		"D:P(A;;FA;;;SY)":                          false,
		"D:(A;;FA;;;SY)(A;ID;FA;;;BA)":             false,
		"O:BAG:BA":                                 false,
		"D:(A;;FA;;;SY)S:AI(AU;IDSA;FA;;;WD)":      true,
		"D:AI(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)": false,
		"D:(OA;;CR;ab721a53-1e2f-11d0-9819-00aa0040529b;;WD)(A;;FA;;;SY)": true,
	} {
		sd := sdBytes(t, sddl)
		if got := oldStyleList(sd); got != want {
			t.Errorf("%s: %v", sddl, got)
		}
		for n := range sd { // a damaged one is never read past its end
			_ = oldStyleList(sd[:n])
		}
	}
}

// An old style list of a disk image is put back as it was stored, on a file, a
// folder and a link, in a folder that passes on more access than it gave. A list
// of inherited entries is inherited from the new folder, as in a folder restore.
func TestImageOldStyleListGainsNothing(t *testing.T) {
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
	get := windows.NewLazySystemDLL("advapi32.dll").NewProc("GetKernelObjectSecurity")
	stored := func(p string) string {
		t.Helper()
		h, err := openOwn(p, windows.READ_CONTROL)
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
	for _, c := range []MetaChoices{{ACLs: true}, {ACLs: true, Owners: true}} {
		for _, p := range paths {
			if applied, _, err := osSetSecurity(p, sdBytes(t, "O:BAG:BA"+list), c, p == link); err != nil || !applied {
				t.Fatalf("%s: applied %v, %v", p, applied, err)
			}
			if got := stored(p); got != list {
				t.Errorf("%s %+v: %s, recorded %s", p, c, got, list)
			}
		}
	}
	if got := stored(inside); got != before {
		t.Errorf("the file inside the folder, and behind the link, changed from %s to %s", before, got)
	}
	// Why Extract sets a folder before the file in it: the file keeps its list
	// then, and gains the folder's entries the other way round.
	setBoth := func(paths ...string) string {
		t.Helper()
		for _, p := range paths {
			sd := sdBytes(t, "O:BAG:BA"+list)
			if p == sub {
				sd = sdBytes(t, "O:BAG:BAD:AI(A;OICI;FA;;;BU)(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;WD)")
			}
			if _, _, err := osSetSecurity(p, sd, MetaChoices{ACLs: true}, false); err != nil {
				t.Fatal(err)
			}
		}
		return stored(inside)
	}
	if got := setBoth(sub, inside); got != list {
		t.Errorf("after its folder, the file has %s, recorded %s", got, list)
	}
	if got := setBoth(inside, sub); got == list {
		t.Errorf("a folder set after its file adds nothing to it: %s", got)
	}
	if _, _, err := osSetSecurity(f, sdBytes(t, "O:BAG:BAD:AI(A;ID;FA;;;SY)(A;ID;FA;;;BA)"), MetaChoices{ACLs: true}, false); err != nil {
		t.Fatal(err)
	}
	if got := stored(f); !strings.HasPrefix(got, "D:AI") || !strings.Contains(got, "(A;ID;FA;;;WD)") || strings.Contains(got, "(A;;") {
		t.Errorf("inherited entries do not come from the folder it is in: %s", got)
	}
	if _, _, err := osSetSecurity(f, sdBytes(t, "O:BAG:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)"), MetaChoices{ACLs: true}, false); err != nil {
		t.Fatal(err)
	}
	if got := stored(f); !strings.HasPrefix(got, "D:P") || strings.Contains(got, "WD)") {
		t.Errorf("a protected list: %s", got)
	}
}
