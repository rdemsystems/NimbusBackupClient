//go:build unix

package pbscommon

import (
	"os"
	"syscall"
	"testing"
)

// pipeFD returns a descriptor of its own (the reader takes and closes it)
// from which content can be read.
func pipeFD(t *testing.T, content string) int {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.WriteString(content)
	w.Close()
	fd, err := syscall.Dup(int(r.Fd()))
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return fd
}
