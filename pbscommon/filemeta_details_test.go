package pbscommon

import (
	"encoding/json"
	"strings"
	"testing"
)

// The details added on 2026-12-05 travel in the details file and older readers
// ignore them: a round trip keeps each, and an old record (without them)
// reads as none.
func TestFileMetaEntryDetailsRoundTrip(t *testing.T) {
	in := FileMetaEntry{
		Path: "a/b.txt", Attrs: 0x80020, Accessed: 133000000000000000, ShortName: "B~1.TXT",
		ObjectID: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, Reparse: 0x9000001a,
		Streams: []StreamEntry{
			{Name: "small", Size: 3, Data: []byte("abc")},
			{Name: "big", Size: 50 << 20, Ref: "backup.pstr1.didx", Off: 4096},
		},
	}
	dir := FileMetaEntry{Path: "a", IsDir: true, CaseSensitive: true, Attrs: 0x4010}
	raw, err := json.Marshal([]FileMetaEntry{in, dir})
	if err != nil {
		t.Fatal(err)
	}
	var out []FileMetaEntry
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("got %d entries", len(out))
	}
	g := out[0]
	if g.Accessed != in.Accessed || g.ShortName != in.ShortName || string(g.ObjectID) != string(in.ObjectID) || g.Reparse != in.Reparse {
		t.Errorf("details lost: %+v", g)
	}
	if g.Streams[1].Ref != "backup.pstr1.didx" || g.Streams[1].Off != 4096 || g.Streams[1].Size != 50<<20 || g.Streams[1].Data != nil {
		t.Errorf("stream in the store: %+v", g.Streams[1])
	}
	if !out[1].CaseSensitive {
		t.Errorf("case sensitive flag lost: %+v", out[1])
	}
	// A record from before: none of the new fields appear in it.
	old, _ := json.Marshal(FileMetaEntry{Path: "x", Attrs: 32})
	for _, k := range []string{`"at"`, `"sn"`, `"cs"`, `"oid"`, `"r":`} {
		if strings.Contains(string(old), k) {
			t.Errorf("an entry without the details writes %s: %s", k, old)
		}
	}
	// The store names are archive names PBS takes.
	if n := StreamStoreName("backup"); n != "backup.pstr1.didx" {
		t.Errorf("store name %q", n)
	}
}

func TestDetailLines(t *testing.T) {
	var r FileMetaApplyResult
	if l := r.DetailLines(); len(l) != 0 {
		t.Errorf("nothing recorded, lines %v", l)
	}
	r = FileMetaApplyResult{SACLSkipped: 3, ShortNames: 2, ShortNamesFailed: 1, ShortNameErr: "x: denied", ObjectIDs: 1, EncryptedDirs: 1}
	joined := strings.Join(r.DetailLines(), "\n")
	for _, want := range []string{"Audit lists (SACL) recorded for 3", "Security privilege", "Short (8.3) names: put back on 2, not on 1 (x: denied", "Object IDs: put back on 1", "Encrypted folders: marked encrypted again on 1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "not on 0") {
		t.Errorf("a zero failure count is mentioned:\n%s", joined)
	}
}

// A stream the backup did not store is never restored as an empty stream.
func TestSpillSkipsEmptyAndStored(t *testing.T) {
	m := &CombinedBackupFileMeta{Archives: map[string]*BackupFileMeta{"a": {Entries: []FileMetaEntry{
		{Path: "x", Streams: []StreamEntry{{Name: "e", Size: 0}, {Name: "r", Size: 5, Ref: "a.pstr1.didx"}, {Name: "k", Size: 5, Skipped: "unreadable"}}},
	}}}}
	n, err := SpillStreams(nil, m) // nothing inline to spill: the client is not touched
	if err != nil || n != 0 {
		t.Errorf("spilled %d, err %v", n, err)
	}
}
