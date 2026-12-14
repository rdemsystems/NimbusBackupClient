package pbscommon

import (
	"os"
	"runtime/debug"
	"sync"
)

// The memory a restore takes next to what it keeps. Go lets the heap grow to
// twice what is in use before it collects, so a restore that keeps 160 MiB
// (nearly all of it decoded chunks) took 340. Collecting at one and a half
// times gives a quarter of that back. A restore takes as long as before, as
// chunks hold nothing the collector has to follow; what does (names kept in
// memory, say) makes it at most double the collector's own work.
//
// Not a fixed limit (debug.SetMemoryLimit): the collector works against one
// without end as soon as what is in use comes near it, and how much that is
// depends on the restore. Reading 5 million files took nearly three times as
// long with a limit just below what was in use. A percentage follows it.

// restoreGCPercent is the GOGC value while a restore runs (Go's own is 100).
const restoreGCPercent = 50

var restoreHeap struct {
	mu   sync.Mutex
	runs int
	was  int
}

// SmallerHeap makes the process collect garbage sooner until the function it
// returns is called; of several at once, until the last is. Where the user set
// GOGC or GOMEMLIMIT, nothing is changed: what they chose is used.
func SmallerHeap() (done func()) {
	if os.Getenv("GOGC") != "" || os.Getenv("GOMEMLIMIT") != "" {
		return func() {}
	}
	h := &restoreHeap
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.runs++; h.runs == 1 {
		h.was = debug.SetGCPercent(restoreGCPercent)
	}
	return sync.OnceFunc(func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.runs--; h.runs == 0 {
			debug.SetGCPercent(h.was)
		}
	})
}
