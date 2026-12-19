// Command salvanza-auth-helper checks one web interface sign-in with PAM for
// the background service (gui/webui, auth_system_linux.go), then exits.
//
// The service is built without cgo, so it cannot call libpam itself. This
// helper loads libpam and libc at run time (github.com/ebitengine/purego,
// no C compiler needed) in a process of its own: whatever a PAM module or
// the loader does, it cannot take the backup service down with it, and the
// service keeps Go's own thread start-up.
//
// It reads one authproto.Request as JSON on standard input and writes one
// authproto.Response as JSON on standard output. The password comes only on
// standard input, never on the command line or in the environment. It runs
// as root only (the service's own user); anyone else gets
// ResultUnavailable.
package main

import (
	"encoding/json"
	"io"
	"os"
	"runtime"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// maxRequest is the largest request read: a name and a password of at most
// 1 KiB each (gui/webui MaxPasswordBytes), in base64 and JSON.
const maxRequest = 16 * 1024

func main() {
	// PAM modules keep state per thread in places: the whole check runs on
	// this one.
	runtime.LockOSThread()
	// The answer goes to a private copy of standard output; standard output
	// itself then points at standard error, so whatever a PAM module or a
	// program it starts prints cannot get into the answer.
	os.Exit(run(os.Stdin, answerOutput()))
}

func run(in io.Reader, out io.Writer) int {
	var req authproto.Request
	resp := authproto.Response{Result: authproto.ResultError, Message: "the request could not be read"}
	if err := json.NewDecoder(io.LimitReader(in, maxRequest)).Decode(&req); err == nil {
		resp = check(req)
	}
	wipe(req.Password)
	if err := json.NewEncoder(out).Encode(resp); err != nil {
		return 1
	}
	return 0
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
