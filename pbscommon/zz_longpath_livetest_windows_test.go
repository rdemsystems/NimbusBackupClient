//go:build windows

package pbscommon

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// longVolumeFS names the file system of the volume p is on ("" when unknown).
func longVolumeFS(p string) string {
	r, err := windows.UTF16PtrFromString(filepath.VolumeName(p) + `\`)
	if err != nil {
		return ""
	}
	var fs [64]uint16
	if windows.GetVolumeInformation(r, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) != nil {
		return ""
	}
	return windows.UTF16ToString(fs[:])
}

// longDACL reads the access list of p (any length) as SDDL.
func longDACL(t *testing.T, p string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(LongPath(p), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read the permissions of %s: %v", p, err)
	}
	return sd.String()
}

// longSetDACL gives p a protected access list of its own.
func longSetDACL(t *testing.T, p, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(LongPath(p), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatalf("set the permissions of %s: %v", p, err)
	}
}

// longTree is a tree whose paths are well over MAX_PATH (260 characters).
type longTree struct {
	src     string
	files   map[string]string // relative path: content
	data    string            // has a stream "note"
	hidden  string            // hidden and read-only
	ownPerm []string          // permissions of their own, or inherited from such a folder
}

// makeLongTree makes, below root\src, five folders of 63 characters each with
// a file in each (the paths go from under the 248 where the \\?\ form starts
// to well over 260), and in the deepest a file with a stream, a hidden and
// read-only file, a file and a folder with permissions of their own.
func makeLongTree(t *testing.T, root string) longTree {
	t.Helper()
	lt := longTree{src: filepath.Join(root, "src"), files: map[string]string{}}
	rel := ""
	for i := 0; i < 5; i++ {
		rel = filepath.Join(rel, fmt.Sprintf("%02d-%s", i, strings.Repeat("abcdefghij", 6)))
		lt.files[filepath.Join(rel, fmt.Sprintf("level-%d.txt", i))] = fmt.Sprintf("level %d", i)
	}
	lt.data = filepath.Join(rel, "data with a stream.txt")
	lt.hidden = filepath.Join(rel, "hidden and read-only.txt")
	perm := filepath.Join(rel, "own permissions.txt")
	permDir := filepath.Join(rel, "folder with own permissions")
	inner := filepath.Join(permDir, "inner.txt")
	lt.ownPerm = []string{perm, permDir, inner}
	lt.files[lt.data] = "the main content"
	lt.files[lt.hidden] = "hidden and read-only"
	lt.files[perm] = "permissions of its own"
	lt.files[inner] = "inherits from its folder"
	if err := os.MkdirAll(filepath.Join(lt.src, permDir), 0o755); err != nil {
		t.Fatal(err)
	}
	for r, content := range lt.files {
		if err := os.WriteFile(filepath.Join(lt.src, r), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(lt.src, lt.data)+":note", []byte("stream content"), 0o644); err != nil {
		t.Fatalf("make the stream: %v", err)
	}
	// The administrators and SYSTEM keep full control, so the clean-up can
	// remove them.
	longSetDACL(t, filepath.Join(lt.src, perm), "D:(A;;FA;;;BA)(A;;FA;;;SY)(A;;FR;;;BU)")
	longSetDACL(t, filepath.Join(lt.src, permDir), "D:(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)(A;OICI;0x1200a9;;;BU)")
	hp, _ := windows.UTF16PtrFromString(LongPath(filepath.Join(lt.src, lt.hidden)))
	if err := windows.SetFileAttributes(hp, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_READONLY); err != nil {
		t.Fatal(err)
	}
	longest := 0
	for r := range lt.files {
		longest = max(longest, len(filepath.Join(lt.src, r)))
	}
	t.Logf("longest path %d characters", longest)
	return lt
}

// backUpAndRestore backs up from (lt.src, or the same tree reached another
// way) and restores it below root, in order and in parallel, checking that
// everything came back and that no \\?\ form was stored or shown.
func (lt longTree) backUpAndRestore(t *testing.T, from, root string) {
	t.Helper()
	archive, a, meta := backUp(t, from)
	if n := len(a.ReadErrors); n != 0 {
		t.Errorf("%d read errors, the first: %q", n, a.ReadErrors[:min(n, 3)])
	}
	for _, s := range append(append([]string{}, a.ReadErrors...), a.SkippedFiles...) {
		if strings.Contains(s, `\\?\`) {
			t.Errorf("a message shows the \\\\?\\ form: %s", s)
		}
	}
	if bytes.Contains(archive, []byte(`\\?\`)) {
		t.Error("the archive holds the \\\\?\\ form of a path")
	}
	if meta == nil {
		t.Fatal("no details were recorded")
	}
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		for _, s := range e.Streams {
			if strings.Contains(s.Skipped, `\\?\`) {
				t.Errorf("%s: stream %s recorded with %q", e.Path, s.Name, s.Skipped)
			}
		}
		return true
	})

	for _, parallel := range []bool{false, true} {
		how := map[bool]string{false: "restore", true: "parallel restore"}[parallel]
		dest := filepath.Join(root, map[bool]string{false: "seq", true: "par"}[parallel])
		_, ex := restoreWith(t, archive, meta, dest, parallel)
		for _, f := range ex {
			if f.Skipped {
				t.Errorf("%s: %s skipped: %s", how, f.Path, f.SkipReason())
			}
		}
		for r, content := range lt.files {
			if b, err := os.ReadFile(filepath.Join(dest, r)); err != nil || string(b) != content {
				t.Errorf("%s: %s restored as %q, %v", how, r, b, err)
			}
		}
		if b, err := os.ReadFile(filepath.Join(dest, lt.data) + ":note"); err != nil || string(b) != "stream content" {
			t.Errorf("%s: the stream restored as %q, %v", how, b, err)
		}
		hp, _ := windows.UTF16PtrFromString(LongPath(filepath.Join(dest, lt.hidden)))
		const want = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_READONLY
		if at, err := windows.GetFileAttributes(hp); err != nil || at&want != want {
			t.Errorf("%s: attributes %#x, %v; want hidden and read-only", how, at, err)
		}
		for _, r := range lt.ownPerm {
			if _, err := os.Lstat(filepath.Join(dest, r)); err != nil {
				continue // reported above
			}
			s, d := longDACL(t, filepath.Join(lt.src, r)), longDACL(t, filepath.Join(dest, r))
			if s != d {
				t.Errorf("%s: %s permissions\n  %s, want\n  %s", how, r, d, s)
			}
		}
	}
}

// longPathSetup skips unless the temporary folder is on NTFS and the backup
// privilege can be switched on (an elevated run), as a service backup has it.
func longPathSetup(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	// Removed in the \\?\ form first: from a share on Windows 7 Go lists a
	// folder by its name, which fails for a long one.
	t.Cleanup(func() { _ = os.RemoveAll(LongPath(root)) })
	if fs := longVolumeFS(root); fs != "NTFS" {
		t.Skipf("the temporary folder is on %q, not NTFS", fs)
	}
	if !EnableBackupPrivilege() {
		t.Skip("needs the backup privilege (run elevated)")
	}
	return root
}

// A folder backup with the backup privilege on (as the service runs one), of
// a tree whose paths are well over MAX_PATH, and its restore: the content, an
// alternate data stream, the hidden and read-only attributes and permissions
// of their own all come back (issue #182). Windows builds before 15063
// (Server 2016, Windows 7) failed every such path with "The system cannot
// find the path specified".
func TestLongPathBackupAndRestore(t *testing.T) {
	root := longPathSetup(t)
	lt := makeLongTree(t, root)
	lt.backUpAndRestore(t, lt.src, root)
}

// The same backup read from a shadow copy through a link of the length the
// service's is (C:\Windows\system32\config\systemprofile\AppData\Roaming\
// Salvanza\VSS\{GUID}): the \\?\ form of a path through the link still
// reaches the shadow copy. Opt-in (PBS_LONGPATH_VSS=1): it makes a shadow copy
// of the temporary folder's volume, and removes it at the end.
func TestLongPathBackupFromShadowCopy(t *testing.T) {
	if os.Getenv("PBS_LONGPATH_VSS") == "" {
		t.Skip("set PBS_LONGPATH_VSS=1 (makes a shadow copy, elevated)")
	}
	root := longPathSetup(t)
	vol := filepath.VolumeName(root)
	if len(vol) != 2 {
		t.Skipf("the temporary folder %s is not on a local drive", root)
	}
	lt := makeLongTree(t, root)
	ps := func(script string) (string, error) {
		out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	out, err := ps(`$r = (Get-WmiObject -List Win32_ShadowCopy).Create('` + vol + `\', 'ClientAccessible'); ` +
		`$s = Get-WmiObject Win32_ShadowCopy | Where-Object { $_.ID -eq $r.ShadowID }; $s.ID + '|' + $s.DeviceObject`)
	id, dev, ok := strings.Cut(out, "|")
	if err != nil || !ok || !strings.HasPrefix(dev, `\\?\GLOBALROOT\`) {
		t.Skipf("no shadow copy made here: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := ps(`Get-WmiObject Win32_ShadowCopy | Where-Object { $_.ID -eq '` + id + `' } | ForEach-Object { $_.Delete() }`); err != nil {
			t.Errorf("remove shadow copy %s: %v: %s", id, err, out)
		}
	})
	linkDir := filepath.Join(root, `Windows\system32\config\systemprofile\AppData\Roaming\Salvanza\VSS`)
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(linkDir, id)
	// As the app makes it (snapshot.SymlinkSnapshot): os.Symlink.
	if err := os.Symlink(dev+`\`, link); err != nil {
		t.Fatalf("link to the shadow copy: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	if fi, err := os.Lstat(link); err == nil {
		if d, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && d.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
			// Go makes a file link when it cannot tell the target is a folder.
			t.Logf("os.Symlink made a file link to %s; made again as a folder link", dev)
			_ = os.Remove(link)
			if out, err := exec.Command("cmd", "/c", "mklink", "/d", link, dev+`\`).CombinedOutput(); err != nil {
				t.Fatalf("mklink /d: %v: %s", err, out)
			}
		}
	}
	from := filepath.Join(link, strings.TrimPrefix(lt.src, vol))
	t.Logf("backing up %s (%d characters before the tree)", from, len(from))
	lt.backUpAndRestore(t, from, root)
}
