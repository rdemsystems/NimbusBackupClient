package pbscommon

import (
	"bytes"
	"crypto/rand"
	"io"
	"os"
	"runtime"
	"testing"
)

// A restored file's content is copied through a block used again for the next
// file: io.Copy made a new 32 KiB block for each one (issue #180).
func TestCopyPooledUsesNoNewBlock(t *testing.T) {
	data := make([]byte, 100*1024+7)
	rand.Read(data)
	f, err := os.CreateTemp(t.TempDir(), "copy")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pr := &PXARReader{}
	copyOnce := func(hash bool) {
		pr.hashFiles = hash
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		sum, err := pr.copyPayload(f, io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))))
		if err != nil || hash != (sum != nil) {
			t.Fatalf("copy: %v, sum %x", err, sum)
		}
	}
	copyOnce(false)
	got, err := os.ReadFile(f.Name())
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("copied %d bytes (%v), want the %d", len(got), err, len(data))
	}
	copyOnce(true)

	// Under the race detector a sync.Pool drops one block in four on purpose,
	// so about 8 KiB a file is normal there. A new block for each file is
	// 32 KiB: the limit is half of that, over enough files to even out.
	const runs = 400
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < runs; i++ {
		copyOnce(false)
	}
	runtime.ReadMemStats(&after)
	if per := (after.TotalAlloc - before.TotalAlloc) / runs; per >= 16<<10 {
		t.Fatalf("%d bytes allocated a file copied", per)
	}
}
