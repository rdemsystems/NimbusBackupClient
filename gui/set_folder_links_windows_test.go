//go:build windows

package main

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// mklinkForTest runs mklink with flag (/J a junction, /D a folder symbolic
// link); false when Windows does not let this account make that kind.
func mklinkForTest(t *testing.T, flag, link, target string) bool {
	t.Helper()
	out, err := exec.Command("cmd", "/c", "mklink", flag, link, target).CombinedOutput()
	if err != nil {
		t.Logf("mklink %s %s: %v: %s", flag, link, err, out)
		return false
	}
	return true
}

// Junctions and folder symbolic links count as links, as the set's folder,
// above it and inside it; a plain folder with the attributes Windows gives
// its own folders (hidden, system, read-only) does not.
func TestSetFolderJunctions(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	target := filepath.Join(base, "System32-like")
	realDir := filepath.Join(base, "real")
	docs := filepath.Join(base, "Docs")
	for _, d := range []string{target, filepath.Join(realDir, "Documents"), filepath.Join(docs, "Plain")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("attrib", "+H", "+S", "+R", filepath.Join(docs, "Plain")).CombinedOutput(); err != nil {
		t.Fatalf("attrib: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("attrib", "-H", "-S", "-R", filepath.Join(docs, "Plain")).Run() })
	for _, kind := range []struct {
		name, flag string
		must       bool
	}{
		{"junction", "/J", true},
		{"folder symbolic link", "/D", false},
	} {
		t.Run(kind.name, func(t *testing.T) {
			dir := filepath.Join(base, strings.ReplaceAll(kind.name, " ", "-"))
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			asSet := filepath.Join(dir, "AsSet")
			above := filepath.Join(dir, "Above")
			inside := filepath.Join(docs, "Inside-"+strings.TrimPrefix(kind.flag, "/"))
			for _, l := range [][2]string{{asSet, target}, {above, realDir}, {inside, target}} {
				if !mklinkForTest(t, kind.flag, l[0], l[1]) {
					if kind.must {
						t.Fatalf("no %s made", kind.name)
					}
					t.Skipf("no %s here", kind.name)
				}
			}
			if err := setFolderLinkProblem(asSet); err == nil || !strings.Contains(err.Error(), "is a symbolic link or junction") {
				t.Errorf("set folder a %s: %v", kind.name, err)
			}
			if err := setFolderLinkProblem(filepath.Join(above, "Documents")); err == nil || !strings.Contains(err.Error(), "is reached through") {
				t.Errorf("set folder below a %s: %v", kind.name, err)
			}
			if err := setFolderLinkProblem(docs); err != nil {
				t.Errorf("a %s inside the set folder refused the folder: %v", kind.name, err)
			}
			guard := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil).Place()
			for _, p := range []string{filepath.Join(inside, "kernel32.dll"), `\\?\` + filepath.Join(inside, "x", "y.txt")} {
				if why := guard(p); !strings.Contains(why, "symbolic link or junction") {
					t.Errorf("written through a %s: %s: %q", kind.name, p, why)
				}
			}
			// The link itself: the guard lets it be made or removed as a
			// link; a folder the restore makes there is refused.
			if why := guard(inside); why != "" {
				t.Errorf("the %s itself: %q", kind.name, why)
			}
			if why := linkInPlaceOf(`\\?\` + inside); !strings.Contains(why, "in the place of what is restored") {
				t.Errorf("a folder restored in the place of a %s: %q", kind.name, why)
			}
		})
	}
	// Windows' own attributes on a plain folder: not a link.
	guard := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil).Place()
	if why := guard(filepath.Join(docs, "Plain", "a.txt")); why != "" {
		t.Errorf("a hidden, system, read-only folder: %q", why)
	}
	if why := linkOnTheWay(docs, filepath.Join(docs, "Plain", "a.txt")); why != "" {
		t.Errorf("a hidden, system, read-only folder on the way: %q", why)
	}
	if why := linkInPlaceOf(filepath.Join(docs, "Plain")); why != "" {
		t.Errorf("a hidden, system, read-only folder in its own place: %q", why)
	}
}

// A reparse point that names no other place (a third party's tag, as a cloud
// file or a deduplicated file has its own) is not a link: not the set's
// folder, not a folder on the way, not one in the place of a folder. Skipped
// where this account may not set one.
func TestSetFolderOtherReparsePoint(t *testing.T) {
	base := realTempDir(t)
	stubRunFolders(t, base, testPlaces(), true)
	docs := filepath.Join(base, "Docs")
	tagged := filepath.Join(docs, "Tagged")
	if err := os.MkdirAll(tagged, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := setTestReparseTag(tagged); err != nil {
		t.Skipf("no reparse point set here: %v", err)
	}
	t.Cleanup(func() { _ = deleteTestReparseTag(tagged) })
	fi, err := os.Lstat(tagged)
	if err != nil {
		t.Fatal(err)
	}
	if st, ok := fi.Sys().(*syscall.Win32FileAttributeData); !ok || st.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		t.Skip("the folder has no reparse point after all")
	}
	if pbscommon.IsLinkEntry(tagged, fi) {
		t.Fatalf("a reparse point of tag %#x taken as a link", testReparseTag)
	}
	if err := setFolderLinkProblem(tagged); err != nil {
		t.Errorf("as the set's folder: %v", err)
	}
	// Nothing below the test's own tag can be opened (no filter driver owns
	// it, "The file cannot be accessed by the system"), so a set folder below
	// it is not tried here; a real cloud or dedup driver serves those.
	guard := mustLinkGuard(t, ScheduledJob{ID: "m", BackupType: "machine", ImageFolders: []string{docs}}, nil).Place()
	if why := guard(filepath.Join(tagged, "a.txt")); why != "" {
		t.Errorf("on the way: %q", why)
	}
	if why := linkInPlaceOf(tagged); why != "" {
		t.Errorf("in the place of a folder: %q", why)
	}
}

// A set's folder's identity: a junction is a link both by name and on the
// handle opened on it (as when one is put there after the name was looked
// at); a plain folder has the same identity each time it is read, and
// another folder another one.
func TestReadFolderIDJunction(t *testing.T) {
	base := realTempDir(t)
	plain := filepath.Join(base, "plain")
	other := filepath.Join(base, "other")
	for _, d := range []string{plain, other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	junction := filepath.Join(base, "junction")
	if !mklinkForTest(t, "/J", junction, plain) {
		t.Fatal("no junction made")
	}
	if _, link, err := readFolderID(junction); err != nil || !link {
		t.Errorf("readFolderID of a junction: link %v, %v", link, err)
	}
	if _, link, err := openedFolderID(junction); err != nil || !link {
		t.Errorf("the handle of a junction: link %v, %v", link, err)
	}
	first, link, err := readFolderID(plain)
	if err != nil || link || first == (folderID{}) {
		t.Fatalf("a plain folder: %+v, link %v, %v", first, link, err)
	}
	if again, _, _ := readFolderID(plain); again != first {
		t.Errorf("read again: %+v, then %+v", first, again)
	}
	if o, _, _ := readFolderID(other); o == first {
		t.Errorf("another folder has the same identity %+v", o)
	}
	if _, _, err := readFolderID(filepath.Join(base, "missing")); !os.IsNotExist(err) {
		t.Errorf("a folder that is not there: %v", err)
	}
}

// testReparseTag is a tag of no Microsoft product (no high bit) that names
// no other place (no name surrogate bit).
const testReparseTag = 0x00001234

// testReparseGUID is the GUID a third party's reparse point carries.
var testReparseGUID = [16]byte{0x5a, 0x1f, 0x7e, 0x2b, 0x9c, 0x44, 0x4d, 0x10, 0x8e, 0x21, 0x6f, 0x03, 0xa7, 0xb2, 0xc4, 0xd9}

// setTestReparseTag puts a reparse point of testReparseTag on the empty
// folder dir (FSCTL_SET_REPARSE_POINT, a REPARSE_GUID_DATA_BUFFER with 4
// bytes of data).
func setTestReparseTag(dir string) error {
	buf := make([]byte, 28)
	binary.LittleEndian.PutUint32(buf[0:], testReparseTag)
	binary.LittleEndian.PutUint16(buf[4:], 4)
	copy(buf[8:24], testReparseGUID[:])
	copy(buf[24:], "test")
	return testReparseIoctl(dir, 0x000900A4, buf)
}

// deleteTestReparseTag takes it off again (FSCTL_DELETE_REPARSE_POINT).
func deleteTestReparseTag(dir string) error {
	buf := make([]byte, 24)
	binary.LittleEndian.PutUint32(buf[0:], testReparseTag)
	copy(buf[8:24], testReparseGUID[:])
	return testReparseIoctl(dir, 0x000900AC, buf)
}

func testReparseIoctl(dir string, code uint32, buf []byte) error {
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var n uint32
	return windows.DeviceIoControl(h, code, &buf[0], uint32(len(buf)), nil, 0, &n, nil)
}
