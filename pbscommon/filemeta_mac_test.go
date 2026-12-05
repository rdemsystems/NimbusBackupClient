package pbscommon

import (
	"encoding/json"
	"testing"
)

func TestHasMacACL(t *testing.T) {
	for _, c := range []struct {
		text string
		want bool
	}{
		{"", false},
		{"!#acl 1\n", false},
		{"!#acl 1\nuser:FFFFEEEE-DDDD-CCCC-BBBB-AAAA000001F5:pbstest:501:allow:read\n", true},
	} {
		if got := HasMacACL(c.text); got != c.want {
			t.Errorf("HasMacACL(%q) = %v, want %v", c.text, got, c.want)
		}
	}
}

// An entry without macOS details serializes exactly as before, so older
// readers and older blobs are unaffected; one with them round-trips.
func TestFileMetaEntryMacFieldsJSON(t *testing.T) {
	b, err := json.Marshal(FileMetaEntry{Path: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"p":"a","s":0,"a":0}` {
		t.Errorf("plain entry = %s", b)
	}
	in := FileMetaEntry{Path: "a", MacACL: "!#acl 1\ngroup:ABCDEFAB-CDEF-ABCD-EFAB-CDEF0000000C:everyone:12:deny:delete\n"}
	b, err = json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out FileMetaEntry
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.MacACL != in.MacACL {
		t.Errorf("round trip: %+v", out)
	}
	if MacOnlyDetails(out) != "ACL" {
		t.Errorf("MacOnlyDetails = %q", MacOnlyDetails(out))
	}
}
