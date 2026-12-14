package pbscommon

import (
	"runtime/debug"
	"sync"
	"testing"
)

// gcPercent is the setting now.
func gcPercent() int {
	p := debug.SetGCPercent(100)
	debug.SetGCPercent(p)
	return p
}

// The setting is lowered while any restore runs, and is what it was before
// after the last, whatever their order.
func TestSmallerHeap(t *testing.T) {
	t.Setenv("GOGC", "")
	t.Setenv("GOMEMLIMIT", "")
	defer debug.SetGCPercent(debug.SetGCPercent(130))
	one := SmallerHeap()
	two := SmallerHeap()
	one()
	one() // a second call of the same is nothing
	if got := gcPercent(); got != restoreGCPercent {
		t.Errorf("%d%% while the second restore runs, want %d", got, restoreGCPercent)
	}
	two()
	if got := gcPercent(); got != 130 {
		t.Errorf("%d%% after the last restore, want 130 as before", got)
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); SmallerHeap()() }()
	}
	wg.Wait()
	if got := gcPercent(); got != 130 {
		t.Errorf("%d%% after restores at the same time, want 130", got)
	}
}

// What the user set in the environment is left alone.
func TestSmallerHeapLeavesTheUsersSetting(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(130))
	for _, env := range [][2]string{{"GOGC", "200"}, {"GOGC", "off"}, {"GOMEMLIMIT", "600MiB"}} {
		t.Run(env[0]+"="+env[1], func(t *testing.T) {
			t.Setenv("GOGC", "")
			t.Setenv("GOMEMLIMIT", "")
			t.Setenv(env[0], env[1])
			done := SmallerHeap()
			if got := gcPercent(); got != 130 {
				t.Errorf("%d%%, want it left at 130", got)
			}
			done()
			if got := gcPercent(); got != 130 {
				t.Errorf("%d%% afterwards, want 130", got)
			}
		})
	}
}
