//go:build windows

package pbscommon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestWinMetaCollectSpeed times the metadata collector on a real tree
// (PBS_META_SPEED, default C:\Program Files; at most 30000 items; opt-in with
// PBS_WINMETA=1), twice, so the second pass is warm: it shows what the details
// recorded for each item cost per file. It uses only calls that older versions
// have too, so the same test measures them.
func TestWinMetaCollectSpeed(t *testing.T) {
	if os.Getenv("PBS_WINMETA") == "" {
		t.Skip("set PBS_WINMETA=1")
	}
	root := os.Getenv("PBS_META_SPEED")
	if root == "" {
		root = `C:\Program Files`
	}
	for pass := 1; pass <= 3; pass++ {
		c := NewNTFSMetaCollector(root, "h")
		n := 0
		start := time.Now()
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil || n >= 30000 {
				return nil
			}
			n++
			_ = c.Collect(p, info, info.IsDir())
			return nil
		})
		el := time.Since(start)
		t.Logf("pass %d: %d items in %v: %.0f us per item", pass, n, el.Round(time.Millisecond), float64(el.Microseconds())/float64(max(n, 1)))
	}
}
