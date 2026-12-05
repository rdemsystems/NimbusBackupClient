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

func TestMacCreatedRoundTrip(t *testing.T) {
	for _, ns := range []int64{0, 1, 99, 100, 1420167845123456789, -1, -150, 1796439470301003515} {
		c, r := UnixNanoToCreated(ns)
		if r > 99 {
			t.Fatalf("%d: rest %d", ns, r)
		}
		if got := CreatedToUnixNano(c, r); got != ns {
			t.Errorf("%d -> (%d, %d) -> %d", ns, c, r, got)
		}
	}
	// 1970-01-01 is the FILETIME epoch offset; Windows reads Created alone.
	if c, _ := UnixNanoToCreated(0); c != 116444736000000000 {
		t.Errorf("epoch = %d", c)
	}
}

func TestMacRestorableFlags(t *testing.T) {
	rec := uint32(UFHidden | UFImmutable | UFCompressed | UFTracked | SFImmutable | 0x00080000) // + SF_RESTRICTED
	a, l := MacRestorableFlags(rec, false)
	if a != UFHidden|UFImmutable || l != UFCompressed|UFTracked|SFImmutable|0x00080000 {
		t.Errorf("user: apply %s, left %s", MacFlagNames(a), MacFlagNames(l))
	}
	a, l = MacRestorableFlags(rec, true)
	if a != UFHidden|UFImmutable|SFImmutable || l != UFCompressed|UFTracked|0x00080000 {
		t.Errorf("root: apply %s, left %s", MacFlagNames(a), MacFlagNames(l))
	}
	if n := MacFlagNames(UFImmutable | UFHidden | 0x00080000); n != "uchg,hidden,0x80000" {
		t.Errorf("names = %q", n)
	}
	if d := MacOnlyDetails(FileMetaEntry{Flags: UFCompressed}); d != "" {
		t.Errorf("system flags only: %q", d)
	}
	if d := MacOnlyDetails(FileMetaEntry{Flags: UFHidden}); d != "file flags hidden" {
		t.Errorf("hidden: %q", d)
	}
	if d := MacOnlyDetails(FileMetaEntry{MacXattrs: map[string][]byte{"com.apple.ResourceFork": {1}}}); d != "1 extended attributes kept in the metadata (com.apple.ResourceFork)" {
		t.Errorf("xattrs: %q", d)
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
