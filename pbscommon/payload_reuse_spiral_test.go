package pbscommon

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A run that reuses a few files out of chunks that otherwise hold content
// nobody refers to any more must not leave the next snapshots in a state where
// the same few files are reused every day and everything else is read (issue
// #180: 342 files reused out of 12.9 million, day after day). The snapshot
// after a run like that may read more, but once nothing changes the next run
// must reuse every file.
func TestReuseHealsAfterAPartialRun(t *testing.T) {
	splitPaddingAllowance = 3000
	defer func() { splitPaddingAllowance = 0 }()
	root := t.TempDir()
	mt := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	const n = 120
	for i := 0; i < n; i++ {
		writeRandomFile(t, filepath.Join(root, fmt.Sprintf("f%03d.dat", i)), 6000+i*13, mt)
	}
	store := map[[32]byte][]byte{}
	r1 := runSplitBackup(t, root, store, nil)

	// Everything but the first three files changes (new content, new time).
	later := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := 3; i < n; i++ {
		writeRandomFile(t, filepath.Join(root, fmt.Sprintf("f%03d.dat", i)), 6000+i*13, later)
	}
	r2 := runSplitBackup(t, root, store, r1)
	checkRestore(t, "run 2", r2, root)
	t.Logf("run 2: reused %d, padding %d, over-padding %d, misses %s", r2.reuse.Stats.Files, r2.reuse.Stats.Padding, r2.reuse.Stats.OverPadding, r2.reuse.Stats.MissSummary())

	// Nothing changes any more: within two runs every file is reused.
	r3 := runSplitBackup(t, root, store, r2)
	checkRestore(t, "run 3", r3, root)
	t.Logf("run 3: reused %d, padding %d, over-padding %d, read %d", r3.reuse.Stats.Files, r3.reuse.Stats.Padding, r3.reuse.Stats.OverPadding, len(r3.opened))
	r4 := runSplitBackup(t, root, store, r3)
	checkRestore(t, "run 4", r4, root)
	st := r4.reuse.Stats
	t.Logf("run 4: reused %d, padding %d, over-padding %d, read %d", st.Files, st.Padding, st.OverPadding, len(r4.opened))
	if len(r4.opened) != 0 || st.Files != n {
		t.Errorf("run 4: nothing changed, yet %d files were read and %d of %d reused (over-padding %d)", len(r4.opened), st.Files, n, st.OverPadding)
	}
}

// A file in a chunk that is mostly dead (nothing in the previous snapshot refers
// to its other bytes) is read again instead of dragging the chunk in; a file
// in a chunk that its neighbours fill is reused.
func TestReuseRefusesAChunkOfDeadBytes(t *testing.T) {
	// chunks of 100 bytes: f1's record [0,20) leaves 80 dead bytes in chunk 0;
	// f2's record [100,200) fills chunk 1.
	prev := synthPrev(map[string][2]uint64{"f1": {0, 4}, "f2": {100, 84}}, 3)
	r := NewPayloadReuse(prev, func() error { return nil }, func([32]byte, uint64) error { return nil })
	r.PaddingAllowance = 50
	if _, _, ok, err := r.Reuse(prevFile(prev, "f1"), 0); err != nil || ok {
		t.Fatalf("f1 in a mostly dead chunk: ok=%v err=%v, want it read", ok, err)
	}
	if _, _, ok, err := r.Reuse(prevFile(prev, "f2"), 0); err != nil || !ok {
		t.Fatalf("f2 in a full chunk: ok=%v err=%v, want it reused", ok, err)
	}
	if r.Stats.OverPadding != 1 || r.Stats.Files != 1 {
		t.Errorf("stats %+v", r.Stats)
	}
}

func TestReuseMissReasons(t *testing.T) {
	root := t.TempDir()
	mt := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	for _, n := range []string{"keep", "size", "time", "gone"} {
		writeRandomFile(t, filepath.Join(root, n), 5000, mt)
	}
	store := map[[32]byte][]byte{}
	r1 := runSplitBackup(t, root, store, nil)
	os.Remove(filepath.Join(root, "gone"))
	writeRandomFile(t, filepath.Join(root, "size"), 5001, mt)
	writeRandomFile(t, filepath.Join(root, "time"), 5000, mt.Add(time.Hour))
	writeRandomFile(t, filepath.Join(root, "new"), 10, mt)
	r2 := runSplitBackup(t, root, store, r1)
	st := r2.reuse.Stats
	if st.Files != 1 || st.MissNew != 1 || st.MissSize != 1 || st.MissTime != 1 {
		t.Errorf("stats %+v", st)
	}
	if st.MissSummary() == "" {
		t.Error("no summary")
	}
}
