package main

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Many parts rotated out within the same second each keep their own name, in
// order, and every line written is in one of them. Two parts of the same
// second used to get the same name, and the second replaced the first.
func TestRotatedPartsOfOneSecondAllKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "backup-20261215-010000-docs.log")
	// As a run's own log: every part kept.
	l, err := NewRotatingLogger(path, 2000, runLogParts)
	if err != nil {
		t.Fatal(err)
	}
	const n = 3000
	for i := 0; i < n; i++ {
		if err := l.Write(fmt.Sprintf("[%d] %s\n", i, strings.Repeat("x", 90))); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l.WaitCompressed()
	for _, name := range strings.Fields(dirList(t, dir)) {
		if strings.HasPrefix(name, filepath.Base(path)+".") && !strings.HasSuffix(name, ".gz") {
			t.Errorf("%s not compressed yet when WaitCompressed returned", name)
		}
	}
	parts := waitForParts(t, dir, filepath.Base(path))
	if len(parts) < 100 {
		t.Fatalf("only %d parts rotated out, want about 150", len(parts))
	}

	seen := make([]int, n)
	last := -1
	for _, name := range append(parts, filepath.Base(path)) {
		lines := readLogPart(t, filepath.Join(dir, name))
		for i, line := range lines {
			var k int
			if _, err := fmt.Sscanf(line, "[%d]", &k); err != nil {
				t.Fatalf("%s: line %q", name, line)
			}
			if i == 0 && k <= last {
				t.Errorf("%s starts at line %d, after a part that went to %d: names out of order", name, k, last)
			}
			seen[k]++
			last = k
		}
	}
	for k, c := range seen {
		if c != 1 {
			t.Errorf("line %d is in the parts %d times", k, c)
		}
	}
}

// A part that is there both plain and compressed counts once: cleanup keeps
// maxFiles parts, and removes both forms of the oldest.
func TestCleanupCountsAPartOnce(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "x.log")
	for _, name := range []string{"x.log", "x.log.20261215-010001", "x.log.20261215-010001.gz", "x.log.20261215-010002.gz", "x.log.20261215-010003.gz"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := cleanupOldLogs(base, 3); err != nil {
		t.Fatal(err)
	}
	if got := dirList(t, dir); got != "x.log x.log.20261215-010001 x.log.20261215-010001.gz x.log.20261215-010002.gz x.log.20261215-010003.gz" {
		t.Fatalf("three parts, three kept: removed some, left %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.log.20261215-010004.gz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cleanupOldLogs(base, 3); err != nil {
		t.Fatal(err)
	}
	if got := dirList(t, dir); got != "x.log x.log.20261215-010002.gz x.log.20261215-010003.gz x.log.20261215-010004.gz" {
		t.Fatalf("four parts, three kept: left %s", got)
	}
}

// waitForParts waits until every part rotated out of base is compressed and
// returns their names, oldest first.
func waitForParts(t *testing.T, dir, base string) []string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var parts []string
		plain := 0
		for _, name := range strings.Fields(dirList(t, dir)) {
			if !strings.HasPrefix(name, base+".") {
				continue
			}
			if strings.HasSuffix(name, ".gz") {
				parts = append(parts, name)
			} else {
				plain++
			}
		}
		if plain == 0 {
			sort.Strings(parts)
			return parts
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d parts still not compressed", plain)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func readLogPart(t *testing.T, p string) []string {
	t.Helper()
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var r io.Reader = f
	if strings.HasSuffix(p, ".gz") {
		z, err := gzip.NewReader(f)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		defer func() { _ = z.Close() }()
		r = z
	}
	var lines []string
	s := bufio.NewScanner(r)
	for s.Scan() {
		lines = append(lines, s.Text())
	}
	if err := s.Err(); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return lines
}

func dirList(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return strings.Join(names, " ")
}
