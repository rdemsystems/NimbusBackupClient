package pbscommon

import (
	"fmt"
	"strings"
	"testing"
)

func TestPrevFilesLookup(t *testing.T) {
	p := &PreviousSplitArchive{}
	if _, ok := p.File("x"); ok || p.Len() != 0 {
		t.Fatal("empty lookup found something")
	}
	const n = prevRecBlock + 1234 // more than one block of records
	key := (&EntryMeta{Xattrs: []Xattr{{Name: "user.x", Value: []byte("1")}}}).Key()
	want := func(i int) PreviousFile {
		f := PreviousFile{Mode: 0o100644, UID: uint32(i), GID: 7, Nanos: uint32(i % 1000), Secs: int64(1e9 + i), Size: uint64(i * 3), Offset: uint64(i) << 20}
		if i%5 == 0 {
			f.Meta = key
		}
		return f
	}
	name := func(i int) string { return fmt.Sprintf("dir %d/sub/file %07d.txt", i/30, i) }
	for i := 0; i < n; i++ {
		p.put(name(i), want(i))
	}
	// A long folder path, and a name longer than a block of names.
	long := strings.Repeat("long folder name/", 300) + strings.Repeat("n", prevNameBlock+10)
	p.put(long, want(1))
	if p.Len() != n+1 || len(p.files.metas) != 1 {
		t.Fatalf("Len %d, %d reuse keys", p.Len(), len(p.files.metas))
	}
	for _, i := range []int{0, 1, 5, 29, 30, prevRecBlock - 1, prevRecBlock, n - 1} {
		got, ok := p.File(name(i))
		if !ok || got.Size != want(i).Size || got.Offset != want(i).Offset || got.UID != want(i).UID || string(got.Meta) != string(want(i).Meta) {
			t.Fatalf("file %d: %+v %v, want %+v", i, got, ok, want(i))
		}
	}
	if got, ok := p.File(long); !ok || got.UID != 1 {
		t.Fatalf("long path: %+v %v", got, ok)
	}
	if _, ok := p.File("dir 0/sub/file 0000000.tx"); ok {
		t.Fatal("a path that is not there found")
	}
	// The same path again replaces the record, as a map would.
	p.put(name(3), PreviousFile{Size: 99})
	if got, _ := p.File(name(3)); got.Size != 99 || p.Len() != n+1 {
		t.Fatalf("replaced: %+v, Len %d", got, p.Len())
	}
	// The same name in other folders, at the top and in a folder not seen:
	// each its own file, none found by another's path.
	p.put("same.txt", PreviousFile{Size: 1})
	p.put("dir 0/same.txt", PreviousFile{Size: 2})
	p.put("dir 1/same.txt", PreviousFile{Size: 3})
	for rel, size := range map[string]uint64{"same.txt": 1, "dir 0/same.txt": 2, "dir 1/same.txt": 3} {
		if got, ok := p.File(rel); !ok || got.Size != size {
			t.Fatalf("%s: %+v %v, want size %d", rel, got, ok, size)
		}
	}
	for _, rel := range []string{"dir 2/same.txt", "nowhere/same.txt", "dir 0/sub", "dir 0"} {
		if _, ok := p.File(rel); ok {
			t.Fatalf("%s found", rel)
		}
	}
	var total, count uint64
	seen := map[string]bool{}
	p.Each(func(rel string, f PreviousFile) {
		count++
		if g, ok := p.File(rel); !ok || g.Size != f.Size || g.Offset != f.Offset || g.UID != f.UID {
			t.Fatalf("Each gave %s, not found again", rel)
		}
		seen[rel] = true
	})
	if len(seen) != n+4 || !seen[long] || !seen["same.txt"] || !seen[name(n-1)] {
		t.Fatalf("Each: %d paths", len(seen))
	}
	count -= 3
	if total = p.TotalSize(); count != uint64(n+1) || total == 0 {
		t.Fatalf("Each saw %d, TotalSize %d", count, total)
	}
}

// Two paths with the same hash are both found, each with its own record.
func TestPrevFilesSameHash(t *testing.T) {
	p := &PreviousSplitArchive{}
	p.put("a", PreviousFile{Size: 1})
	// Make "b" hash like "a": the slot of b's hash already holds a's record.
	ia := p.files.byHash[p.files.hash(0, "a")]
	p.files.byHash[p.files.hash(0, "b")] = ia
	p.put("b", PreviousFile{Size: 2}) // b's slot is a's: b goes to the second map
	if a, ok := p.File("a"); !ok || a.Size != 1 {
		t.Fatalf("a: %+v %v", a, ok)
	}
	if b, ok := p.File("b"); !ok || b.Size != 2 {
		t.Fatalf("b: %+v %v", b, ok)
	}
	if len(p.files.more) != 1 || p.Len() != 2 {
		t.Fatalf("second map %d, Len %d", len(p.files.more), p.Len())
	}
	p.put("b", PreviousFile{Size: 3})
	if b, _ := p.File("b"); b.Size != 3 || p.Len() != 2 {
		t.Fatalf("b replaced: %+v, Len %d", b, p.Len())
	}
}
