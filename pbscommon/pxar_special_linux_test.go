//go:build linux

package pbscommon

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// The dev_t split matches pxar's Device::from_dev_t / to_dev_t and glibc's
// makedev for large numbers too.
func TestDevNumbers(t *testing.T) {
	for _, c := range [][2]uint64{{1, 3}, {7, 200}, {300, 70000}, {0xabcd1234, 0xdcba5678}} {
		dev := unix.Mkdev(uint32(c[0]), uint32(c[1]))
		ma, mi := DevMajorMinor(dev)
		if ma != c[0] || mi != c[1] || DevFromMajorMinor(ma, mi) != dev {
			t.Errorf("%v: dev %#x split %d:%d", c, dev, ma, mi)
		}
	}
}

// FIFOs, sockets and device nodes are an ENTRY (with a DEVICE record for a
// device), listed by kind in the catalog, and restored with mknod.
func TestSpecialFilesRoundTrip(t *testing.T) {
	root := os.Geteuid() == 0
	src := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(src, "fifo"), 0o640); err != nil {
		t.Fatal(err)
	}
	sockDir, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(sockDir)
	l, err := net.Listen("unix", filepath.Join(sockDir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := os.Rename(filepath.Join(sockDir, "s"), filepath.Join(src, "sock")); err != nil {
		t.Fatal(err)
	}
	if root {
		if err := unix.Mknod(filepath.Join(src, "chr"), unix.S_IFCHR|0o620, int(unix.Mkdev(300, 70000))); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mknod(filepath.Join(src, "blk"), unix.S_IFBLK|0o600, int(unix.Mkdev(7, 200))); err != nil {
			t.Fatal(err)
		}
	}
	var buf, cat bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func(b []byte) error { cat.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}
	if len(a.SkippedFiles) != 0 {
		t.Errorf("skipped: %v", a.SkippedFiles)
	}
	raw := buf.Bytes()
	if root {
		// chr: FILENAME, ENTRY (56 bytes), DEVICE major 300 minor 70000.
		i := bytes.Index(raw, []byte("chr\x00"))
		d := raw[i+4+56:]
		if binary.LittleEndian.Uint64(d[0:8]) != PXAR_DEVICE || binary.LittleEndian.Uint64(d[8:16]) != 32 ||
			binary.LittleEndian.Uint64(d[16:24]) != 300 || binary.LittleEndian.Uint64(d[24:32]) != 70000 {
			t.Errorf("chr record: %x", d[:32])
		}
	}
	// fifo: FILENAME, ENTRY, then straight to the next FILENAME.
	i := bytes.Index(raw, []byte("fifo\x00"))
	if binary.LittleEndian.Uint64(raw[i+5+56:]) != PXAR_FILENAME {
		t.Error("fifo's ENTRY is followed by something other than the next FILENAME")
	}
	entries, err := ParseCatalog(cat.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) < 3 {
		t.Errorf("catalog: %+v", entries)
	}

	for _, parallel := range []bool{false, true} {
		dest := t.TempDir()
		pr := NewPXARReader(raw)
		pr.SetRestoreOwnership(true)
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		var res []PXARExtractedFile
		if parallel {
			res, err = pr.ExtractWithRewriterParallel(rw, nil, true, 2)
		} else {
			res, err = pr.ExtractWithRewriter(rw, nil, true)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res {
			if f.Skipped {
				t.Errorf("skipped %s: %s", f.Path, f.SkipReason)
			}
		}
		for _, n := range []string{"fifo", "sock", "chr", "blk"} {
			s, serr := os.Lstat(filepath.Join(src, n))
			d, derr := os.Lstat(filepath.Join(dest, n))
			if serr != nil {
				continue
			}
			if derr != nil {
				t.Errorf("%s not restored: %v", n, derr)
				continue
			}
			ss, ds := s.Sys().(*syscall.Stat_t), d.Sys().(*syscall.Stat_t)
			if ss.Mode != ds.Mode || ss.Rdev != ds.Rdev || !s.ModTime().Equal(d.ModTime()) {
				t.Errorf("%s: mode %o rdev %#x time %v, want %o %#x %v", n, ds.Mode, ds.Rdev, d.ModTime(), ss.Mode, ss.Rdev, s.ModTime())
			}
		}
	}
}
