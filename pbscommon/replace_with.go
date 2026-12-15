package pbscommon

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ReplaceWith calls mk to make a link or special file at osp, in the place of
// the file or link that is there. That one is moved aside first and goes back
// when mk fails, so a restore that cannot make the new one (no right to make
// links here, a file system without them) leaves what was there.
func ReplaceWith(osp string, mk func() error) error {
	aside, err := asideName(osp)
	if err != nil {
		return err
	}
	if err := os.Rename(osp, aside); err != nil {
		return fmt.Errorf("remove existing: %w", err)
	}
	if err := mk(); err != nil {
		if back := moveBack(aside, osp); back != nil {
			// Not wrapped: no caller may take this for the reason it knows.
			return fmt.Errorf("%v; what was there is now called %s (%v)", err, filepath.Base(aside), back)
		}
		return err
	}
	if err := removeAside(aside); err != nil {
		// Windows moves a running program aside but does not delete it.
		if os.Remove(osp) != nil {
			return fmt.Errorf("made, but what was there before could not be removed and is now called %s: %v", filepath.Base(aside), err)
		}
		if back := moveBack(aside, osp); back != nil {
			return fmt.Errorf("not made: what was there could not be removed (%v), and is now called %s (%v)", err, filepath.Base(aside), back)
		}
		return fmt.Errorf("remove existing: %w", err)
	}
	return nil
}

// moveBack tries for half a second on Windows, where another program (a virus
// scanner) may have the file open for a moment.
func moveBack(aside, osp string) error {
	var err error
	for try := 0; try < 25; try++ {
		if err = os.Rename(aside, osp); err == nil || runtime.GOOS != "windows" {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
	return err
}

// asideName is a free name next to osp, like those of the files a restore is
// still writing.
func asideName(osp string) (string, error) {
	dir, base := filepath.Split(osp)
	pattern := PartTempPattern(base)
	for try := 0; try < 100; try++ {
		p := dir + strings.Replace(pattern, "*.part", strconv.FormatUint(uint64(rand.Uint32()), 10)+".part", 1)
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p, nil
		}
	}
	return "", fmt.Errorf("no free name to move %s to", base)
}
