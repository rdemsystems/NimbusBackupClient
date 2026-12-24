//go:build windows

package pbscommon

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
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

// A stream opened relative to the file's handle reads what its path does; a
// stream that is not there is an error, and readStreamOf falls back to the
// path (a folder's streams are always read by path).
func TestReadStreamRelative(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "f.txt")
	body := bytes.Repeat([]byte("0123456789"), 5000)
	for _, w := range []struct{ path, data string }{{f, "main"}, {f + ":s1", string(body)}, {f + ":empty", ""}, {dir + ":ds", "folder stream"}} {
		if err := os.WriteFile(w.path, []byte(w.data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h, err := openMetaHandle(f, false)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	got, err := readStreamRelative(h, "s1")
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("relative read: %d bytes, %v", len(got), err)
	}
	if got, err := readStreamRelative(h, "empty"); err != nil || len(got) != 0 {
		t.Fatalf("empty stream: %q, %v", got, err)
	}
	if _, err := readStreamRelative(h, "missing"); err == nil {
		t.Fatal("a stream that is not there was read")
	}
	if _, err := readStreamOf(h, true, f, "missing"); err == nil {
		t.Fatal("readStreamOf read a stream that is not there")
	}
	dh, err := openMetaHandle(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(dh)
	if got, err := readStreamOf(dh, false, dir, "ds"); err != nil || string(got) != "folder stream" {
		t.Fatalf("folder stream: %q, %v", got, err)
	}
	streams, _ := streamsAndEAsOf(h, true, f, new(int64), nil)
	if len(streams) != 2 {
		t.Fatalf("streams: %+v", streams)
	}
	budget := int64(MaxStreamBytesTotal)
	streams, _ = streamsAndEAsOf(h, true, f, &budget, nil)
	for _, s := range streams {
		if s.Skipped != "" || (s.Name == "s1" && !bytes.Equal(s.Data, body)) {
			t.Errorf("stream %s: %q", s.Name, s.Skipped)
		}
	}
}

// Past maxHeldBytes in the temporary file a stream is not held: it is read
// from its file after the walk, as before, and nothing is lost.
func TestHeldStreamsLimit(t *testing.T) {
	old := maxHeldBytes
	maxHeldBytes = 450
	defer func() { maxHeldBytes = old }()
	src := t.TempDir()
	c := NewNTFSMetaCollector(src, "h")
	c.streamBudget = 0
	for i := 0; i < 4; i++ {
		f := filepath.Join(src, fmt.Sprintf("f%d.txt", i))
		if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f+":s", bytes.Repeat([]byte{'x'}, 200), 0o644); err != nil {
			t.Fatal(err)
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
	held := 0
	for _, p := range pend {
		if !p.Entry.pending || p.data != nil {
			t.Errorf("%s: %+v", p.Path, p)
		}
		if p.held != nil {
			held++
		}
	}
	if len(pend) != 4 || held != 2 {
		t.Errorf("%d pending, %d held; want 4 and 2", len(pend), held)
	}
	_ = CloseCollector(c)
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
