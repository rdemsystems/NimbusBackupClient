//go:build !unix

package pbscommon

import (
	"os"
	"testing"
)

// Archives written on Windows keep the fixed permissions and owner, and record
// the full modification time.
func TestEntryMetaLegacyShape(t *testing.T) {
	fi, err := os.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	mode, uid, gid, secs, nanos := entryMeta(fi, IFREG)
	if mode != IFREG|0o777 || uid != 1000 || gid != 1000 || nanos != uint32(fi.ModTime().Nanosecond()) || secs != uint64(fi.ModTime().Unix()) {
		t.Errorf("got %o %d %d %d %d", mode, uid, gid, secs, nanos)
	}
	if posixFidelity {
		t.Error("posixFidelity must be false on Windows")
	}
}
