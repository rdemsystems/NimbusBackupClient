package pbscommon

import (
	"strings"
	"testing"
)

// A restored entry's debug line names its extended attributes, never their
// values (one could hold anything).
func TestExtractedDebugLine(t *testing.T) {
	f := &PXARExtractedFile{Path: "/r/a.txt", Size: 5, Mode: 0o640, RawMode: 0o100640, UID: 1000, GID: 100,
		Meta: &EntryMeta{Xattrs: []Xattr{{Name: "user.note", Value: []byte("xattr-value-secret")}}}}
	got := f.DebugLine()
	for _, want := range []string{"Restored file: /r/a.txt", "5 bytes", "mode 0640", "owner 1000:100", "extended attributes user.note"} {
		if !strings.Contains(got, want) {
			t.Errorf("DebugLine() = %q, lacks %q", got, want)
		}
	}
	if strings.Contains(got, "xattr-value-secret") {
		t.Errorf("DebugLine() has an attribute's value: %q", got)
	}
	f = &PXARExtractedFile{Path: "/r/b", IsDir: true, Mode: 0o755}
	if got := f.DebugLine(); !strings.Contains(got, "Restored folder: /r/b") || strings.Contains(got, "bytes") {
		t.Errorf("a folder's line: %q", got)
	}
}
