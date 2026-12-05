package imagefs

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

// Stream names from an image go into a path (dest:name): one that could
// point elsewhere is refused.
func TestValidStreamName(t *testing.T) {
	for name, want := range map[string]bool{
		"Zone.Identifier":     true,
		"com.dropbox.attrs":   true,
		"ünïcode stream":      true,
		"":                    false,
		`x\..\..\escaped.txt`: false,
		"a/b":                 false,
		"a:$DATA":             false,
		"nul\x00byte":         false,
	} {
		if got := ValidStreamName(name); got != want {
			t.Errorf("ValidStreamName(%q) = %v, want %v", name, got, want)
		}
	}
}

// reparseBuf lays out the reparse data of a symbolic link or a junction as
// NTFS keeps it in $REPARSE_POINT.
func reparseBuf(tag uint32, sub, print string, relative bool) []byte {
	enc := func(s string) []byte {
		var b []byte
		for _, c := range utf16.Encode([]rune(s)) {
			b = binary.LittleEndian.AppendUint16(b, c)
		}
		return b
	}
	hdr := 12
	if tag == ReparseTagMountPoint {
		hdr = 8
	}
	s, p := enc(sub), enc(print)
	d := make([]byte, hdr)
	binary.LittleEndian.PutUint16(d[2:], uint16(len(s)))
	binary.LittleEndian.PutUint16(d[4:], uint16(len(s)))
	binary.LittleEndian.PutUint16(d[6:], uint16(len(p)))
	if relative && tag == ReparseTagSymlink {
		binary.LittleEndian.PutUint32(d[8:], 1)
	}
	d = append(append(d, s...), p...)
	out := make([]byte, 8)
	binary.LittleEndian.PutUint32(out, tag)
	binary.LittleEndian.PutUint16(out[4:], uint16(len(d)))
	return append(out, d...)
}

func TestParseNTFSLink(t *testing.T) {
	l, ok := ParseNTFSLink(reparseBuf(ReparseTagSymlink, `target.txt`, `target.txt`, true))
	if !ok || l.Junction || !l.Relative || l.Target() != "target.txt" {
		t.Errorf("relative symbolic link: %+v %v", l, ok)
	}
	l, ok = ParseNTFSLink(reparseBuf(ReparseTagSymlink, `\??\C:\Windows\win.ini`, `C:\Windows\win.ini`, false))
	if !ok || l.Relative || l.Target() != `C:\Windows\win.ini` {
		t.Errorf("absolute symbolic link: %+v %v", l, ok)
	}
	l, ok = ParseNTFSLink(reparseBuf(ReparseTagMountPoint, `\??\M:\meta\ads`, ``, false))
	if !ok || !l.Junction || l.Target() != `M:\meta\ads` {
		t.Errorf("junction without a print name: %+v %v", l, ok)
	}
	l, _ = ParseNTFSLink(reparseBuf(ReparseTagSymlink, `\??\UNC\srv\share\x`, ``, false))
	if l.Target() != `\\srv\share\x` {
		t.Errorf("UNC target: %q", l.Target())
	}
	if _, ok := ParseNTFSLink(nil); ok {
		t.Error("nothing is not a link")
	}
	if _, ok := ParseNTFSLink(reparseBuf(0x9000601A, "a", "a", false)); ok {
		t.Error("a OneDrive placeholder is not a link")
	}
	b := reparseBuf(ReparseTagSymlink, "abc", "abc", true)
	if _, ok := ParseNTFSLink(b[:len(b)-5]); ok {
		t.Error("a cut-off reparse buffer is accepted")
	}
}

// An EFS file is refused with its reason; a reparse point that is no link too;
// links and folders are not.
func TestNTFSSkipReason(t *testing.T) {
	if got := NTFSSkipReason(Entry{Path: "a", Attrs: 0x4000 | 0x20}); got != EFSReason {
		t.Errorf("EFS file: %q", got)
	}
	if !strings.Contains(EFSReason, "restore the whole disk image") || !strings.Contains(EFSReason, "folder backup") {
		t.Errorf("the reason does not say what to do instead: %q", EFSReason)
	}
	if got := NTFSSkipReason(Entry{Path: "a", Attrs: 0x400, ReparseTag: 0x9000601A}); !strings.Contains(got, "0x9000601A") {
		t.Errorf("OneDrive placeholder: %q", got)
	}
	if got := NTFSSkipReason(Entry{Path: "a", Attrs: 0x400, ReparseTag: ReparseTagSymlink, Symlink: true}); got != "" {
		t.Errorf("a symbolic link is skipped: %q", got)
	}
	if got := NTFSSkipReason(Entry{Path: "d", IsDir: true, Attrs: 0x4000}); got != "" {
		t.Errorf("an encrypted folder is skipped: %q", got)
	}
	if got := NTFSSkipReason(Entry{Path: "plain", Attrs: 0x20}); got != "" {
		t.Errorf("a plain file is skipped: %q", got)
	}
}

// A sparse file's zero blocks become holes, the content and the length stay.
func TestSparseFileWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	s := &sparseFile{f: f}
	var want []byte
	piece := func(b byte, n int) { want = append(want, bytes.Repeat([]byte{b}, n)...) }
	piece(0, 3*sparseBlock)
	piece(7, 100)
	piece(0, 2*sparseBlock+17)
	piece(9, sparseBlock)
	piece(0, 5*sparseBlock) // ends in a hole
	if _, err := s.Write(want[:5000]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write(want[5000:]); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("content differs: %d bytes, want %d", len(got), len(want))
	}
}

// Without the attributes choice nothing is changed about how a file is written.
func TestOpenOutputWithoutAttributes(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	r := NewRestorer(MetaChoices{Times: true}, nil)
	w, finish := r.OpenOutput(f, Entry{Attrs: attrSparse | attrCompressed})
	if w != f {
		t.Error("a sparse or compressed file is treated specially although attributes are off")
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
}
