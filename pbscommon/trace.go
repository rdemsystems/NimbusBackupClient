package pbscommon

import (
	"fmt"
	"io"
	"os"
)

// ProtocolTrace is where the protocol code writes its trace: the HTTP upgrade
// request and answer, the index calls, the writer id and the chunker's sizes.
// Nil (the default) is standard output at the time of the line, as before,
// so the app's and the service's logs keep it. salvanza-cli backup-folder and
// backup-disk send it to standard error with -verbose and nowhere otherwise
// (QuietProtocolTrace), as its other commands do. Set it before a backup
// starts, not while one runs.
var ProtocolTrace io.Writer

// QuietProtocolTrace sends the protocol trace to standard error when verbose
// is set, and nowhere otherwise.
func QuietProtocolTrace(verbose bool) {
	if verbose {
		ProtocolTrace = os.Stderr
		return
	}
	ProtocolTrace = io.Discard
}

// tracef writes one line of the protocol trace (ProtocolTrace).
func tracef(format string, args ...any) {
	w := ProtocolTrace
	if w == nil {
		w = os.Stdout
	}
	_, _ = fmt.Fprintf(w, format, args...)
}

// tracef writes one line of this client's protocol trace: to its Trace when
// set (the app's debug logging), otherwise as the package's tracef.
func (pbs *PBSClient) tracef(format string, args ...any) {
	if pbs != nil && pbs.Trace != nil {
		_, _ = fmt.Fprintf(pbs.Trace, format, args...)
		return
	}
	tracef(format, args...)
}
