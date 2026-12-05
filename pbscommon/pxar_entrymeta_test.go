package pbscommon

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func sampleMeta() *EntryMeta {
	g := uint64(5)
	return &EntryMeta{
		Flags:  FlagNoDump | FlagNoAtime,
		Xattrs: []Xattr{{Name: "user.a", Value: []byte("1")}, {Name: "user.b", Value: nil}},
		ACL: PosixACL{
			Users:         []ACLEntry{{ID: 1001, Perm: 6}},
			Groups:        []ACLEntry{{ID: 2002, Perm: 4}},
			GroupObj:      &g,
			Default:       &ACLDefault{UserObj: 7, GroupObj: 5, Other: 0, Mask: ACLNoMask},
			DefaultUsers:  []ACLEntry{{ID: 1001, Perm: 7}},
			DefaultGroups: []ACLEntry{{ID: 2002, Perm: 5}},
		},
		FCaps:     []byte{1, 2, 3},
		ProjID:    42,
		HasProjID: true,
	}
}

// The records come out in the order and layout of pxar's encoder
// (encode_metadata, write_acls): header (type, full size) then the content.
func TestEntryMetaRecordLayout(t *testing.T) {
	var b bytes.Buffer
	sampleMeta().appendRecords(&b)
	type rec struct {
		typ  uint64
		data string
	}
	want := []rec{
		{PXAR_XATTR, hex.EncodeToString([]byte("user.a\x001"))},
		{PXAR_XATTR, hex.EncodeToString([]byte("user.b\x00"))},
		{PXAR_ACL_USER, "e903000000000000" + "0600000000000000"},
		{PXAR_ACL_GROUP, "d207000000000000" + "0400000000000000"},
		{PXAR_ACL_GROUP_OBJ, "0500000000000000"},
		{PXAR_ACL_DEFAULT, "0700000000000000" + "0500000000000000" + "0000000000000000" + "ffffffffffffffff"},
		{PXAR_ACL_DEFAULT_USER, "e903000000000000" + "0700000000000000"},
		{PXAR_ACL_DEFAULT_GROUP, "d207000000000000" + "0500000000000000"},
		{PXAR_FCAPS, "010203"},
		{PXAR_QUOTA_PROJID, "2a00000000000000"},
	}
	data := b.Bytes()
	for i, w := range want {
		if len(data) < 16 {
			t.Fatalf("record %d missing", i)
		}
		typ := binary.LittleEndian.Uint64(data[0:8])
		size := binary.LittleEndian.Uint64(data[8:16])
		if typ != w.typ {
			t.Fatalf("record %d type %x, want %x", i, typ, w.typ)
		}
		got := hex.EncodeToString(data[16:size])
		if got != w.data {
			t.Errorf("record %d content %s, want %s", i, got, w.data)
		}
		data = data[size:]
	}
	if len(data) != 0 {
		t.Errorf("%d bytes left over", len(data))
	}
}

func TestEntryMetaParseRoundTrip(t *testing.T) {
	m := sampleMeta()
	var b bytes.Buffer
	m.appendRecords(&b)
	got := &EntryMeta{Flags: m.Flags}
	data := b.Bytes()
	for len(data) > 0 {
		typ := binary.LittleEndian.Uint64(data[0:8])
		size := binary.LittleEndian.Uint64(data[8:16])
		if !isMetaRecord(typ) {
			t.Fatalf("not a metadata record: %x", typ)
		}
		if err := got.parseRecord(typ, data[16:size]); err != nil {
			t.Fatal(err)
		}
		data = data[size:]
	}
	if !bytes.Equal(got.Key(), m.Key()) {
		t.Errorf("round trip differs:\n got %+v\nwant %+v", got, m)
	}
	// A second group object, default ACL or capability is refused, as the
	// official decoder refuses it.
	for _, typ := range []uint64{PXAR_ACL_GROUP_OBJ, PXAR_ACL_DEFAULT, PXAR_FCAPS, PXAR_QUOTA_PROJID} {
		var c []byte
		switch typ {
		case PXAR_ACL_DEFAULT:
			c = make([]byte, 32)
		case PXAR_FCAPS:
			c = []byte{9}
		default:
			c = make([]byte, 8)
		}
		if err := got.parseRecord(typ, c); err == nil {
			t.Errorf("second %x record accepted", typ)
		}
	}
	if err := (&EntryMeta{}).parseRecord(PXAR_ACL_USER, make([]byte, 15)); err == nil {
		t.Error("short ACL record accepted")
	}
}

func TestEntryMetaKeyIgnoresXattrOrder(t *testing.T) {
	a := &EntryMeta{Xattrs: []Xattr{{"user.b", []byte("2")}, {"user.a", []byte("1")}}}
	b := &EntryMeta{Xattrs: []Xattr{{"user.a", []byte("1")}, {"user.b", []byte("2")}}}
	if !bytes.Equal(a.Key(), b.Key()) {
		t.Error("order changes the key")
	}
	c := &EntryMeta{Xattrs: []Xattr{{"user.a", []byte("1")}, {"user.b", []byte("3")}}}
	if bytes.Equal(a.Key(), c.Key()) {
		t.Error("a changed value keeps the key")
	}
	if (&EntryMeta{}).Key() != nil || (*EntryMeta)(nil).Key() != nil {
		t.Error("empty details have a key")
	}
	if bytes.Equal((&EntryMeta{Flags: FlagImmutable}).Key(), nil) {
		t.Error("flags alone have no key")
	}
}

func TestChattrFlagMapping(t *testing.T) {
	// flags.rs CHATTR_MAP: FS_IMMUTABLE_FL 0x10 <-> 0x400000, FS_APPEND_FL
	// 0x20 <-> 0x10000, FS_NODUMP_FL 0x40 <-> 0x100000, FS_NOCOW_FL 0x800000
	// <-> 0x80000.
	cases := map[uint64]uint64{0x10: FlagImmutable, 0x20: FlagAppend, 0x40: FlagNoDump, 0x800000: FlagNoCow, 0x80: FlagNoAtime}
	for fs, px := range cases {
		if got := FlagsFromChattr(fs); got != px {
			t.Errorf("FlagsFromChattr(%#x) = %#x, want %#x", fs, got, px)
		}
		if got := ChattrFromFlags(px); got != fs {
			t.Errorf("ChattrFromFlags(%#x) = %#x, want %#x", px, got, fs)
		}
	}
	if FlagsFromChattr(0x80000) != 0 { // FS_EXTENT_FL is not recorded
		t.Error("an unrecorded attribute was mapped")
	}
	if FlagsFromFatAttr(2|4|32) != FlagHidden|FlagSystem|FlagArchive || FatAttrFromFlags(FlagHidden) != 2 {
		t.Error("FAT attribute mapping")
	}
}

func TestValidXattrName(t *testing.T) {
	for name, want := range map[string]bool{
		"user.x": true, "trusted.x": true, "security.NTACL": true, "security.capability": true,
		"security.selinux": false, "system.posix_acl_access": false, "com.apple.quarantine": false, "": false,
	} {
		if ValidXattrName(name) != want {
			t.Errorf("ValidXattrName(%q) != %v", name, want)
		}
	}
	if !XattrInArchive("system.posix_acl_default") || XattrInArchive("security.selinux") {
		t.Error("XattrInArchive")
	}
}

// An archive with records on a file and on a folder lists them on the right
// entries, and the walk and the selective (BST) walk agree.
func TestReaderAttachesRecords(t *testing.T) {
	fileMeta := &EntryMeta{Flags: FlagNoDump, Xattrs: []Xattr{{"user.f", []byte("file")}}}
	dirMeta := sampleMeta()
	rootMeta := &EntryMeta{Xattrs: []Xattr{{"user.root", []byte("r")}}}
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "f"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "zz"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The real writer, with a collector that hands out fixed details.
	saved := collectEntryMetaOS
	defer func() { collectEntryMetaOS = saved }()
	collectEntryMetaOS = func(path string, info os.FileInfo, parentDir string) (*EntryMeta, error) {
		switch filepath.ToSlash(path) {
		case filepath.ToSlash(src):
			return rootMeta, nil
		case filepath.ToSlash(filepath.Join(src, "sub")):
			return dirMeta, nil
		case filepath.ToSlash(filepath.Join(src, "sub", "f")):
			return fileMeta, nil
		}
		return nil, nil
	}
	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx", WriteCB: func(b []byte) error { buf.Write(b); return nil }}
	a.Create()
	if _, err := a.WriteDir(src, "", true); err != nil {
		t.Fatal(err)
	}

	pr := NewPXARReader(buf.Bytes())
	es, err := pr.ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*EntryMeta{}
	for _, e := range es {
		got[e.Path] = e.Meta
	}
	if !bytes.Equal(got["sub"].Key(), dirMeta.Key()) || !bytes.Equal(got["sub/f"].Key(), fileMeta.Key()) {
		t.Fatalf("records not attached: sub %+v, f %+v", got["sub"], got["sub/f"])
	}
	root, ok := pr.rootEntry()
	if !ok || !bytes.Equal(root.Meta.Key(), rootMeta.Key()) {
		t.Errorf("root details %+v", root.Meta)
	}
	var sel []PXARTreeEntry
	if err := pr.walkIncludes(func(e PXARTreeEntry, _ *io.SectionReader) error { sel = append(sel, e); return nil }, []string{"sub/f"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(sel) != 2 || sel[0].Path != "sub" || !bytes.Equal(sel[0].Meta.Key(), dirMeta.Key()) || !bytes.Equal(sel[1].Meta.Key(), fileMeta.Key()) {
		t.Errorf("selective walk: %+v", sel)
	}
	if got["zz"] != nil {
		t.Errorf("a file without details got %+v", got["zz"])
	}
	// The records sit right after each ENTRY: an official-style decoder
	// that requires ENTRY, records, payload in that order finds them so.
	raw := buf.Bytes()
	i := bytes.Index(raw, []byte("sub\x00"))
	if i < 0 {
		t.Fatal("no sub")
	}
	after := raw[i+4+56:]
	if binary.LittleEndian.Uint64(after[0:8]) != PXAR_XATTR {
		t.Errorf("record after sub's ENTRY is %x, not XATTR", binary.LittleEndian.Uint64(after[0:8]))
	}
	// Restoring with the details off leaves them out of the results'
	// application but still reports them.
	dest := t.TempDir()
	res, err := NewPXARReader(raw).ExtractAll(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res {
		if f.ArchivePath == "sub/f" && (f.Meta == nil || f.MetaOpts.Xattrs) {
			t.Errorf("result for sub/f: %+v", f)
		}
	}
}

// A restore on a system without the hooks notes what it could not apply and
// carries on.
func TestApplyWithoutHooksNotes(t *testing.T) {
	savedX, savedS, savedF := applyXattrsOS, applySecurityOS, applyFlagsOS
	defer func() { applyXattrsOS, applySecurityOS, applyFlagsOS = savedX, savedS, savedF }()
	applyXattrsOS, applySecurityOS, applyFlagsOS = nil, nil, nil
	m := sampleMeta()
	o := EntryMetaOptions{Xattrs: true, Attributes: true}
	if n := applyEntryXattrs("x", m, o); len(n) != 1 {
		t.Errorf("xattr notes %v", n)
	}
	if n := applyEntrySecurity("x", m, o); len(n) != 1 {
		t.Errorf("security notes %v", n)
	}
	if n := ApplyEntryFlags([]PXARExtractedFile{{Path: "x", Meta: m, MetaOpts: o}}); len(n) != 1 {
		t.Errorf("flag notes %v", n)
	}
	if n := applyEntryXattrs("x", m, EntryMetaOptions{}); n != nil {
		t.Errorf("notes with the option off: %v", n)
	}
}
