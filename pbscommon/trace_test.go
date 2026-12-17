package pbscommon

import (
	"bytes"
	"io"
	"os"
	"testing"
)

// The protocol trace goes where ProtocolTrace says, standard output when it
// is not set, and QuietProtocolTrace picks standard error or nowhere.
func TestProtocolTrace(t *testing.T) {
	defer func(w io.Writer) { ProtocolTrace = w }(ProtocolTrace)

	var b bytes.Buffer
	ProtocolTrace = &b
	tracef("Writer id:  %v\n", 7)
	if b.String() != "Writer id:  7\n" {
		t.Errorf("set: got %q", b.String())
	}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdout
	os.Stdout = w
	ProtocolTrace = nil
	tracef("to standard output\n")
	os.Stdout = saved
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if string(out) != "to standard output\n" {
		t.Errorf("unset: got %q on standard output", out)
	}

	QuietProtocolTrace(false)
	if ProtocolTrace != io.Discard {
		t.Errorf("quiet: %v, want io.Discard", ProtocolTrace)
	}
	QuietProtocolTrace(true)
	if ProtocolTrace != io.Writer(os.Stderr) {
		t.Errorf("verbose: %v, want standard error", ProtocolTrace)
	}
}

// A client with its own Trace writes its trace there and nowhere else; one
// without it follows ProtocolTrace.
func TestClientTrace(t *testing.T) {
	defer func(w io.Writer) { ProtocolTrace = w }(ProtocolTrace)
	var global, own bytes.Buffer
	ProtocolTrace = &global
	(&PBSClient{Trace: &own}).tracef("Writer id:  %v\n", 3)
	if own.String() != "Writer id:  3\n" || global.Len() != 0 {
		t.Errorf("own trace %q, global %q", own.String(), global.String())
	}
	(&PBSClient{}).tracef("Writer id:  %v\n", 4)
	if global.String() != "Writer id:  4\n" {
		t.Errorf("without Trace: global %q", global.String())
	}
}
