package pbscommon

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// A run that reuses a few files out of chunks that otherwise hold content
// nobody refers to any more must not leave the next snapshots in a state where
// the same few files are reused every day and everything else is read (issue
// #180: 342 files reused out of 12.9 million, day after day). The snapshot
// after a run like that may read more, but once nothing changes every file is
// reused within three runs, and none of those runs reads more than the few
// files that were reused out of dead chunks.
//
// The data is seeded, so the test gives the same answer every time. With
// random data about one layout in twenty heals in three runs instead of one:
// run 3 reads the third file again (its chunk is mostly dead), which leaves
// the first two in a chunk that is now mostly dead, so run 4 reads those two,
// and run 5 reuses all. Seed 18 is such a layout; seed 1 heals at once.
//
// One more layout is new on every run, so each run tries one the fixed
// seeds do not; its seed is in the subtest's name, and REUSE_SEED=<n>
// replays it (add it to the fixed ones if it ever fails).
func TestReuseHealsAfterAPartialRun(t *testing.T) {
	random := rand.Uint64()
	if s := os.Getenv("REUSE_SEED"); s != "" {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("REUSE_SEED %q: %v", s, err)
		}
		random = n
	}
	for _, seed := range []uint64{1, 18, random} {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) { reuseHealsAfterAPartialRun(t, seed) })
	}
}

func reuseHealsAfterAPartialRun(t *testing.T, seed uint64) {
	splitPaddingAllowance = 3000
	defer func() { splitPaddingAllowance = 0 }()
	rng := rand.New(rand.NewPCG(seed, 42))
	root := t.TempDir()
	mt := time.Date(2025, 5, 6, 7, 8, 9, 0, time.UTC)
	const n = 120
	for i := 0; i < n; i++ {
		writeSeededFile(t, rng, filepath.Join(root, fmt.Sprintf("f%03d.dat", i)), 6000+i*13, mt)
	}
	store := map[[32]byte][]byte{}
	r1 := runSplitBackup(t, root, store, nil)

	// Everything but the first three files changes (new content, new time).
	later := time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC)
	for i := 3; i < n; i++ {
		writeSeededFile(t, rng, filepath.Join(root, fmt.Sprintf("f%03d.dat", i)), 6000+i*13, later)
	}
	prev := runSplitBackup(t, root, store, r1)
	checkRestore(t, "run 2", prev, root)
	t.Logf("run 2: reused %d, padding %d, over-padding %d, misses %s", prev.reuse.Stats.Files, prev.reuse.Stats.Padding, prev.reuse.Stats.OverPadding, prev.reuse.Stats.MissSummary())

	// Nothing changes any more: within three runs every file is reused.
	for run := 3; run <= 5; run++ {
		r := runSplitBackup(t, root, store, prev)
		label := fmt.Sprintf("run %d", run)
		checkRestore(t, label, r, root)
		st := r.reuse.Stats
		t.Logf("%s: reused %d, padding %d, over-padding %d, read %d", label, st.Files, st.Padding, st.OverPadding, len(r.opened))
		if len(r.opened) > 3 {
			t.Errorf("%s: nothing changed, yet %d files were read", label, len(r.opened))
		}
		if len(r.opened) == 0 && st.Files == n {
			return
		}
		prev = r
	}
	t.Errorf("nothing changed for three runs, yet run 5 still read files or reused fewer than %d", n)
}

// writeSeededFile writes n bytes from rng to path, with mt as its times.
func writeSeededFile(t *testing.T, rng *rand.Rand, path string, n int, mt time.Time) {
	t.Helper()
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(rng.Uint32())
	}
	if err := os.WriteFile(path, b, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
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
