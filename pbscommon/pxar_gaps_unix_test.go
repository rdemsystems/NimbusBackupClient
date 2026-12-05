//go:build unix

package pbscommon

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Known gaps of backup and restore (testing/restore-matrix/README.md, "Known
// gaps"). Each subtest shows whether one gap is still there. It passes
// either way: it is a record, not a check. When a gap is closed, its
// subtest says so; the case then becomes a check in the matrix and leaves
// this list.

const envGapReport = "SALVANZA_GAP_REPORT"

func reportGap(t *testing.T, id, title string, present bool, detail string) {
	t.Helper()
	state := "🟠 present"
	if !present {
		state = "🟢 closed: make it a check in the matrix"
	}
	line := fmt.Sprintf("| %s | %s | %s | %s |", id, title, state, detail)
	t.Log("GAP| " + line)
	if path := os.Getenv(envGapReport); path != "" && !isPermChild() {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			_, _ = fmt.Fprintln(f, line)
			_ = f.Close()
		}
	}
}

func TestRestoreGaps(t *testing.T) {
	// GAP-1, closed: richard is uid 1000 on a laptop and 1512 on a desktop.
	// A root restore of their home puts back uid 1000, the archive's, unless
	// the restore maps the owners: uid 1000 as 1512, or every file to one
	// owner (OwnerMap). (A restore run as uid 1512 owns all it restores
	// anyway; the matrix checks that.)
	t.Run("GAP-1 owner mapping", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("needs root")
		}
		src := t.TempDir()
		ssh := filepath.Join(src, "home", ".ssh")
		if err := os.MkdirAll(ssh, 0o700); err != nil {
			t.Fatal(err)
		}
		key := filepath.Join(ssh, "id_ed25519")
		if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{key, ssh, filepath.Join(src, "home")} {
			if err := os.Lchown(p, 1000, 1000); err != nil {
				t.Fatal(err)
			}
		}
		pxar, _, _ := writePosixArchive(t, src)
		restore := func(m *OwnerMap) map[string][2]uint32 {
			dest := t.TempDir()
			pr := NewPXARReader(pxar)
			pr.SetRestoreOwnership(true)
			pr.SetOwnerMap(m)
			res, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, "r", filepath.FromSlash(p)) }, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			FinishDirs(res, true)
			got := map[string][2]uint32{}
			for _, rel := range []string{"", "home", "home/.ssh", "home/.ssh/id_ed25519"} {
				fi, err := os.Lstat(filepath.Join(dest, "r", filepath.FromSlash(rel)))
				if err != nil {
					t.Fatal(err)
				}
				st := fi.Sys().(*syscall.Stat_t)
				got[rel] = [2]uint32{uint32(st.Uid), uint32(st.Gid)}
			}
			return got
		}
		if got := restore(nil); got["home/.ssh/id_ed25519"] != [2]uint32{1000, 1000} {
			t.Errorf("GAP-1: without a map the key is owned by %v, want the recorded 1000:1000", got["home/.ssh/id_ed25519"])
		}
		m, err := ParseOwnerMap("", []string{"1000:1512"}, []string{"1000:1512"})
		if err != nil {
			t.Fatal(err)
		}
		got := restore(m)
		for _, rel := range []string{"home", "home/.ssh", "home/.ssh/id_ed25519"} {
			if got[rel] != [2]uint32{1512, 1512} {
				t.Errorf("GAP-1: with uid and gid 1000 mapped to 1512, %s is owned by %v", rel, got[rel])
			}
		}
		if got[""] != [2]uint32{0, 0} {
			t.Errorf("GAP-1: root's folder changed owner to %v with a map that does not name uid 0", got[""])
		}
		m, err = ParseOwnerMap("1512:1512", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for rel, o := range restore(m) {
			if o != [2]uint32{1512, 1512} {
				t.Errorf("GAP-1: with every file given to 1512:1512, %q is owned by %v", rel, o)
			}
		}
	})

	// GAP-3, closed (ea535223 on Linux, then every Unix system): two names
	// of one file are one HARDLINK record in the archive and one file with
	// two names after a restore.
	t.Run("GAP-3 hard links", func(t *testing.T) {
		src := t.TempDir()
		a, b := filepath.Join(src, "a"), filepath.Join(src, "b")
		if err := os.WriteFile(a, []byte("same file"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(a, b); err != nil {
			t.Fatal(err)
		}
		pxar, _, _ := writePosixArchive(t, src)
		dest := t.TempDir()
		if _, err := NewPXARReader(pxar).ExtractAll(dest); err != nil {
			t.Fatal(err)
		}
		fa, errA := os.Stat(filepath.Join(dest, "a"))
		fb, errB := os.Stat(filepath.Join(dest, "b"))
		if errA != nil || errB != nil {
			t.Fatalf("restore: %v %v", errA, errB)
		}
		if !os.SameFile(fa, fb) {
			t.Error("GAP-3: two names of one file came back as two separate files")
		}
		entries, err := NewPXARReader(pxar).ListEntries()
		if err != nil {
			t.Fatal(err)
		}
		links := 0
		for _, e := range entries {
			if e.IsHardlink {
				links++
			}
		}
		if links != 1 {
			t.Errorf("GAP-3: %d hard link records in the archive, want 1", links)
		}
	})

	// GAP-4, closed (86ec9a99 on Linux, then every Unix system): FIFOs and
	// sockets (and, as root, device nodes) are recorded as entries without
	// data, never opened, and made again by a restore.
	t.Run("GAP-4 special files", func(t *testing.T) {
		src := t.TempDir()
		if err := unix.Mkfifo(filepath.Join(src, "fifo"), 0o644); err != nil {
			t.Fatal(err)
		}
		// A socket path must be short (104 bytes on the BSDs and macOS).
		sockDir, err := os.MkdirTemp("/tmp", "gap-")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.RemoveAll(sockDir) }()
		l, err := net.Listen("unix", filepath.Join(sockDir, "s"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		haveSocket := true
		if err := os.Rename(filepath.Join(sockDir, "s"), filepath.Join(src, "socket")); err != nil {
			t.Logf("socket not moved into the tree (%v): FIFO only", err)
			haveSocket = false
		}
		pxar, _, _ := writePosixArchive(t, src)
		entries, err := NewPXARReader(pxar).ListEntries()
		if err != nil {
			t.Fatal(err)
		}
		kept := map[string]bool{}
		for _, e := range entries {
			kept[e.Path] = true
		}
		if !kept["fifo"] || (haveSocket && !kept["socket"]) {
			t.Errorf("GAP-4: not in the archive (FIFO kept: %v, socket kept: %v)", kept["fifo"], kept["socket"])
		}
		// Short, for the socket's path (104 bytes on the BSDs and macOS).
		dest, err := os.MkdirTemp("/tmp", "gapr-")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.RemoveAll(dest) }()
		if _, err := NewPXARReader(pxar).ExtractAll(dest); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(filepath.Join(dest, "fifo")); err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
			t.Errorf("GAP-4: FIFO not restored: %v %v", fi, err)
		}
		if haveSocket {
			if fi, err := os.Lstat(filepath.Join(dest, "socket")); err != nil || fi.Mode()&os.ModeSocket == 0 {
				t.Errorf("GAP-4: socket not restored: %v %v", fi, err)
			}
		}
	})
}
