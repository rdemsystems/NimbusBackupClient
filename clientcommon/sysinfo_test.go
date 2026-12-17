package clientcommon

import (
	"bufio"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSystemReport(t *testing.T) {
	lines := SystemReport("Salvanza", "2.2.0", []string{t.TempDir()})
	all := strings.Join(lines, "\n")
	for _, want := range []string{"Program: Salvanza 2.2.0", "Operating system: ", "Kernel: ",
		"Architecture: " + runtime.GOOS + "/" + runtime.GOARCH, "Container: ", "Time zone: ", "Locale: ", "File system of "} {
		if !strings.Contains(all, want) {
			t.Errorf("no %q in:\n%s", want, all)
		}
	}
	t.Logf("\n%s", all)
}

// A network path is not looked up, and a lookup that does not answer is
// given up after its time.
func TestFileSystemOfDoesNotWaitForAShare(t *testing.T) {
	old, oldWait := fileSystemLookup, fsLookupTimeout
	block := make(chan struct{})
	t.Cleanup(func() {
		close(block)
		fileSystemLookup, fsLookupTimeout = old, oldWait
	})
	var asked atomic.Int32
	fileSystemLookup = func(string) string {
		asked.Add(1)
		<-block
		return "never"
	}
	fsLookupTimeout = 50 * time.Millisecond
	for _, p := range []string{`\\nas\share\docs`, "//nas/share/docs"} {
		if got := FileSystemOf(p); !strings.Contains(got, "network share") {
			t.Errorf("%s: %q", p, got)
		}
	}
	start := time.Now()
	if got := FileSystemOf("/mnt/gone"); !strings.Contains(got, "no answer in 50ms") {
		t.Errorf("hung lookup: %q", got)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("waited %s", d)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("looked up %d times", n)
	}
}

func TestSynologyAndQnapVersions(t *testing.T) {
	kv := map[string]string{"productversion": "7.2.2", "buildnumber": "72806", "smallfixnumber": "3"}
	if got := synologyVersionFrom(kv); got != "7.2.2 build 72806 update 3" {
		t.Errorf("DSM: %q", got)
	}
	if got := synologyVersionFrom(map[string]string{"majorversion": "6", "minorversion": "2", "buildnumber": "25556"}); got != "6.2 build 25556" {
		t.Errorf("DSM 6: %q", got)
	}
	if synologyVersionFrom(nil) != "" {
		t.Error("no file: not empty")
	}
	conf := "[Misc]\nVersion = 1\n[System]\nModel = TS-453D\nVersion = 5.1.4\nBuild Number = 20231128\n[Other]\nVersion = 9\n"
	if got := qnapVersionFrom(bufio.NewScanner(strings.NewReader(conf))); got != "5.1.4 build 20231128" {
		t.Errorf("QTS: %q", got)
	}
}
