package pbscommon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// With RefuseKeyFileLinks on (the service), a key file that is a symbolic
// link is refused, read or only looked at, and what it points to is never
// read; a plain one is read as before. With it off (the app, the command
// line) the link is followed, as before.
func TestKeyFileLinksRefused(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.json")
	if err := os.WriteFile(plain, []byte(`{"data":"AAAA","fingerprint":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(plain, link); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	t.Cleanup(func() { RefuseKeyFileLinks(false) })

	RefuseKeyFileLinks(false)
	if _, err := ReadKeyFile(link); err != nil {
		t.Errorf("links allowed: %v", err)
	}
	if err := CheckKeyFileNotLink(link); err != nil {
		t.Errorf("links allowed, check: %v", err)
	}

	RefuseKeyFileLinks(true)
	if !KeyFileLinksRefused() {
		t.Fatal("not on")
	}
	if b, err := ReadKeyFile(plain); err != nil || len(b) == 0 {
		t.Errorf("plain file: %q, %v", b, err)
	}
	if _, err := LoadKeyConfig(plain); err != nil {
		t.Errorf("plain key: %v", err)
	}
	if b, err := ReadKeyFile(link); !errors.Is(err, ErrKeyFileLink) || b != nil {
		t.Errorf("link read: %q, %v", b, err)
	}
	if _, err := LoadKeyConfig(link); !errors.Is(err, ErrKeyFileLink) {
		t.Errorf("link loaded: %v", err)
	}
	if err := CheckKeyFileNotLink(link); !errors.Is(err, ErrKeyFileLink) {
		t.Errorf("link check: %v", err)
	}
	if err := CheckKeyFileNotLink(plain); err != nil {
		t.Errorf("plain check: %v", err)
	}
	if err := CheckKeyFileNotLink(filepath.Join(dir, "none.json")); err != nil {
		t.Errorf("missing file check: %v", err)
	}
	if _, err := ReadKeyFile(dir); err == nil {
		t.Error("a folder read as a key file")
	}
}

// The place guard is asked about each file and folder a restore makes, after
// the names on the way: what it refuses is left out with its reason.
func TestPlaceGuard(t *testing.T) {
	dest := t.TempDir()
	var asked []string
	var r RestoreNames
	r.SetPlaceGuard(func(p string) string {
		asked = append(asked, p)
		if filepath.Base(p) == "svc" || filepath.Base(filepath.Dir(p)) == "svc" {
			return "the service's own folder"
		}
		return ""
	})
	if why := r.Folder("svc", filepath.Join(dest, "svc")); why != "the service's own folder" {
		t.Errorf("folder: %q", why)
	}
	if why, _ := r.Claim("svc/k.json", filepath.Join(dest, "svc", "k.json"), false); why != "the service's own folder" {
		t.Errorf("file: %q", why)
	}
	if _, err := os.Stat(filepath.Join(dest, "svc")); err == nil {
		t.Error("the refused folder was made")
	}
	if why, _ := r.Claim("docs/a.txt", filepath.Join(dest, "docs", "a.txt"), false); why != "" {
		t.Errorf("other file: %q", why)
	}
	// The file let through is asked about twice: first, and again once its
	// folder is made (placeAgain).
	if len(asked) != 4 {
		t.Errorf("asked %q", asked)
	}
}
