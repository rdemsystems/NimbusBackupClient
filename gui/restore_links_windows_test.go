//go:build windows

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// linkDACL reads the DACL of the link at path itself, as SDDL.
func linkDACL(t *testing.T, path string) string {
	t.Helper()
	h, err := pbscommon.OpenLinkHandle(path, windows.READ_CONTROL)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("security of %s: %v", path, err)
	}
	return sd.String()
}

func linkAttrs(t *testing.T, path string) uint32 {
	t.Helper()
	h, err := pbscommon.OpenLinkHandle(path, windows.FILE_READ_ATTRIBUTES)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer windows.CloseHandle(h)
	var bi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &bi); err != nil {
		t.Fatal(err)
	}
	return bi.FileAttributes
}

// A restored link gets its own recorded permissions and attributes (as
// Windows' built-in junctions have: everyone denied listing, hidden and
// system), put on the link itself: its target's stay as they were.
func TestRestoreLinkOwnSecurity(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	data := filepath.Join(root, "data")
	for _, d := range []string{target, data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(target, "t.txt"), []byte("t"), 0o644); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(data, "My Music")
	fileLink := filepath.Join(data, "f.lnk.txt")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", fileLink, filepath.Join(target, "t.txt")).CombinedOutput(); err != nil {
		t.Skipf("cannot make a symbolic link here: %v: %s", err, out)
	}
	for _, l := range []string{junction, fileLink} {
		if out, err := exec.Command("icacls", l, "/deny", "*S-1-1-0:(RD)", "/L").CombinedOutput(); err != nil {
			t.Fatalf("icacls: %v: %s", err, out)
		}
		if out, err := exec.Command("attrib", "+H", "+S", l, "/L").CombinedOutput(); err != nil {
			t.Fatalf("attrib: %v: %s", err, out)
		}
	}
	t.Cleanup(func() {
		for _, l := range []string{junction, fileLink} {
			exec.Command("icacls", l, "/remove:d", "*S-1-1-0", "/L").Run()
		}
	})
	targetBefore := linkDACL(t, target)
	wantJ, wantF := linkDACL(t, junction), linkDACL(t, fileLink)

	var out bytes.Buffer
	c := pbscommon.NewNTFSMetaCollector(data, "h")
	a := &pbscommon.PXARArchive{ArchiveName: "t.pxar.didx", MetaCollector: c}
	a.WriteCB = func(b []byte) error { out.Write(b); return nil }
	a.CatalogWriteCB = func(b []byte) error { return nil }
	a.Create()
	if _, err := a.WriteDir(data, "", true); err != nil {
		t.Fatal(err)
	}
	meta, err := c.FinalizeRaw()
	if err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(root, "restored")
	pr := pbscommon.NewPXARReader(out.Bytes())
	pr.SetLinkInfo(linkInfoFor(meta))
	res, err := pr.ExtractFiltered(dest, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	items := aclItems(meta, res)
	for _, it := range items {
		if isLinkItem(it) {
			applyLinkAttributes(it.path, it.entry.Attrs)
		} else {
			applyFileAttributes(it.path, it.entry.Attrs)
		}
	}
	for _, it := range items {
		if err := applyNTFSMetadata(it.path, it.entry, it.sddls); err != nil && !strings.Contains(err.Error(), "owner") {
			t.Errorf("%s: %v", it.path, err)
		}
	}
	rj, rf := filepath.Join(dest, "My Music"), filepath.Join(dest, "f.lnk.txt")
	// The recorded entries: inherited ones (ID) come from the new parent,
	// whose flags Windows works out for itself.
	daclOnly := func(s string) string {
		if i := strings.Index(s, "D:"); i >= 0 {
			s = s[i:]
		}
		var keep []string
		for _, ace := range strings.Split(s, "(") {
			if !strings.Contains(ace, "ID;") {
				keep = append(keep, ace)
			}
		}
		return strings.Join(keep, "(")
	}
	if got := linkDACL(t, rj); daclOnly(got) != daclOnly(wantJ) {
		t.Errorf("junction DACL %q, want %q", got, wantJ)
	}
	if got := linkDACL(t, rf); daclOnly(got) != daclOnly(wantF) {
		t.Errorf("file link DACL %q, want %q", got, wantF)
	}
	for _, l := range []string{rj, rf} {
		if a := linkAttrs(t, l); a&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM {
			t.Errorf("%s attributes %#x, want hidden and system", l, a)
		}
		if a := linkAttrs(t, l); a&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
			t.Errorf("%s is no longer a link", l)
		}
	}
	if got := linkDACL(t, target); got != targetBefore {
		t.Errorf("the target's permissions changed: %q, was %q", got, targetBefore)
	}
	if a := linkAttrs(t, target); a&windows.FILE_ATTRIBUTE_HIDDEN != 0 {
		t.Errorf("the target became hidden")
	}
	for _, l := range []string{rj, rf} {
		exec.Command("icacls", l, "/remove:d", "*S-1-1-0", "/L").Run()
	}
}
