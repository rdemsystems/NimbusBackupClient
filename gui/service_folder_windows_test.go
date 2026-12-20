//go:build service

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"pbscommon"
)

// The service's folder named by its short (8.3) name is the service's
// folder: refused from the web page, by the check, New folder and the place
// guard. Skipped where the volume gives the folder no short name.
func TestServiceFolderShortName(t *testing.T) {
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	// The test's folder (a long test name on the way) has a short form.
	from, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, 1024)
	n, err := windows.GetShortPathName(from, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		t.Skipf("no short name: %v", err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, dir) {
		t.Skipf("the service's folder %s has no other short name here", dir)
	}
	t.Logf("service folder %s, short %s", dir, short)
	web := webActor("mick")
	if err := web.mayWrite(filepath.Join(short, "x")); !isServiceFolderErr(err) {
		t.Errorf("write through the short name: %v", err)
	}
	if _, err := r.a.createFolderFor(web, short, "r7short"); !isServiceFolderErr(err) {
		t.Errorf("new folder through the short name: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "r7short")); err == nil {
		_ = os.Remove(filepath.Join(dir, "r7short"))
		t.Error("a folder was made through the short name")
	}
	if why := web.placeGuard()(filepath.Join(short, "keys", "k.json")); !strings.Contains(why, "service's own folder") {
		t.Errorf("guard through the short name: %q", why)
	}
}

// A name that ends in a dot is one name for the restore's writer (the \\?\
// form) and another for a plain path: the guard follows the path in both
// forms. A link "evil." to the service's folder is not made by a restore,
// and if one is there (made otherwise), a file written through it is
// refused; so is one through "plain." when "plain" is such a link and the
// write is made with a plain path.
func TestServiceFolderDottedLink(t *testing.T) {
	r := newWebRig(t)
	dir, err := getConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	g := webActor("mick").placeGuard()
	evil := filepath.Join(r.dir, "evil.")
	if why := pbscommon.LinkTargetRefused(g, evil, dir); !strings.Contains(why, "service's own folder") {
		t.Errorf("a link evil. to the service's folder: %q", why)
	}
	if why := pbscommon.LinkTargetRefused(g, evil, `\??\`+dir); !strings.Contains(why, "service's own folder") {
		t.Errorf("a junction evil. to the service's folder: %q", why)
	}
	if err := os.Symlink(dir, pbscommon.LongPath(evil)); err != nil {
		t.Skipf("no symbolic link made: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(pbscommon.LongPath(evil)) })
	if why := g(filepath.Join(evil, "config.json")); !strings.Contains(why, "service's own folder") {
		t.Errorf("a file written through evil.: %q", why)
	}
	if why := g(evil); !strings.Contains(why, "service's own folder") {
		t.Errorf("evil. itself (its details): %q", why)
	}
	plain := filepath.Join(r.dir, "plain")
	linkFolderTo(t, plain, dir)
	if why := g(filepath.Join(r.dir, "plain.", "config.json")); !strings.Contains(why, "service's own folder") {
		t.Errorf("a file written through plain. with a plain path: %q", why)
	}
	if why := g(filepath.Join(r.dir, "other.", "f.txt")); why != "" {
		t.Errorf("a folder other. that leads nowhere: %q", why)
	}
}
