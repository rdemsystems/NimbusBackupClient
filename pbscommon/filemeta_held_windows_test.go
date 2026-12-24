//go:build windows

package pbscommon

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Streams past the details file's budget are read during the walk and kept in
// the collector's temporary file, so that the backup stores them without
// opening the files again; a stream over MaxStreamBytes is still read from its
// file then.
func TestCollectHoldsStreamsPastTheBudget(t *testing.T) {
	src := t.TempDir()
	c := NewNTFSMetaCollector(src, "h")
	c.streamBudget = 300 // the first stream fits, the rest go past it
	want := map[string][]byte{}
	for i := 0; i < 5; i++ {
		f := filepath.Join(src, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		body := bytes.Repeat([]byte{byte('a' + i)}, 200+i)
		if err := os.WriteFile(f+":Zone.Identifier", body, 0o644); err != nil {
			t.Fatal(err)
		}
		want[f+":Zone.Identifier"] = body
		if i == 3 {
			big := bytes.Repeat([]byte("B"), MaxStreamBytes+1)
			if err := os.WriteFile(f+":big", big, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		fi, err := os.Lstat(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Collect(f, fi, false); err != nil {
			t.Fatal(err)
		}
	}
	pend := c.PendingStreams()
	if len(pend) != 5 { // four past the budget, one too large
		t.Fatalf("%d pending streams, want 5: %+v", len(pend), pend)
	}
	for _, p := range pend {
		if p.data != nil || p.early {
			t.Errorf("%s: content still in memory", p.Path)
		}
		if p.Entry.Name == "big" {
			if p.held != nil {
				t.Errorf("a stream over MaxStreamBytes was read during the walk")
			}
			continue
		}
		if p.held == nil {
			t.Errorf("%s: not held", p.Path)
			continue
		}
		got, err := io.ReadAll(io.NewSectionReader(p.held.f, p.off, p.n))
		if err != nil {
			t.Fatal(err)
		}
		matched := false
		for k, w := range want {
			if OSPath(k) == p.Path || k == p.Path {
				matched = true
				if !bytes.Equal(got, w) {
					t.Errorf("%s: held %q, want %q", p.Path, got, w)
				}
			}
		}
		if !matched {
			t.Errorf("%s: not a stream of the test", p.Path)
		}
	}
	if _, err := c.FinalizeRaw(); err != nil {
		t.Fatal(err)
	}
	if c.held != nil {
		t.Error("temporary file still open after FinalizeRaw")
	}
}

// A write to the temporary file that failed: every pending stream is read from
// its file again, as before the streams were held.
func TestHeldStreamsAfterAFailedWrite(t *testing.T) {
	src := t.TempDir()
	c := NewNTFSMetaCollector(src, "h")
	c.streamBudget = 0
	f := filepath.Join(src, "f.txt")
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f+":s", []byte("stream"), 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Collect(f, fi, false); err != nil {
		t.Fatal(err)
	}
	if len(c.pending) != 1 || c.pending[0].held == nil {
		t.Fatalf("pending: %+v", c.pending)
	}
	c.heldBad = true
	pend := c.PendingStreams()
	if len(pend) != 1 || pend[0].held != nil || !pend[0].Entry.pending {
		t.Fatalf("after a failed write: %+v", pend)
	}
	if c.held != nil {
		t.Error("temporary file kept after a failed write")
	}
	_ = CloseCollector(c)
}
