//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// What a PAM module writes to standard output goes to standard error, never
// into the answer.
func TestAnswerOutputPrivate(t *testing.T) {
	if os.Getenv("SALVANZA_ANSWER_CHILD") == "1" {
		out := answerOutput()
		_, _ = syscall.Write(1, []byte("module noise on fd 1\n"))
		_, _ = os.Stdout.WriteString("more noise\n")
		_, _ = out.WriteString(`{"result":"ok"}` + "\n")
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestAnswerOutputPrivate$") // #nosec G204 G702 -- the test binary itself
	cmd.Env = append(os.Environ(), "SALVANZA_ANSWER_CHILD=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("child: %v %s", err, stderr.String())
	}
	if stdout.String() != `{"result":"ok"}`+"\n" {
		t.Errorf("answer: %q", stdout.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("module noise")) || !bytes.Contains(stderr.Bytes(), []byte("more noise")) {
		t.Errorf("noise not on standard error: %q", stderr.String())
	}
}
