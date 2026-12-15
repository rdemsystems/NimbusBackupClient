package imagefs

import (
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testdata/ntfs-meta.vhd.gz: a 24 MB NTFS volume (label METATEST) made on
// Windows Server 2022 with, below meta\: files with a protected DACL and an
// owner of its own, alternate data streams (also on a folder), read-only,
// hidden, system, not-indexed and no-archive files and a hidden folder, a
// compressed file and a compressed folder, a sparse file (4 MB, data at 1 MB
// and at the end), a relative file symbolic link, a relative folder symbolic
// link, a junction, an absolute file symbolic link, an EFS-encrypted file and
// files with old creation and modification times.
func loadMetaFixture(t *testing.T) []ImageVolume {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "ntfs-meta.vhd.gz"))
	if err != nil {
		t.Skip("fixture missing: ", err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	vols, _, err := OpenVolumes([]Disk{{Name: "drive-scsi0.img.fidx", R: bytes.NewReader(raw), Size: int64(len(raw)) - 512}}, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return vols
}

func entryOf(t *testing.T, v ImageVolume, path string) Entry {
	t.Helper()
	for _, e := range v.Entries {
		if e.Path == path {
			return e
		}
	}
	t.Fatalf("%s is not in the volume", path)
	return Entry{}
}

// The listing says which entries are links, EFS files, sparse and compressed
// ones, with the attributes, streams and times NTFS records.
func TestNTFSMetaListing(t *testing.T) {
	v := loadMetaFixture(t)[0]
	if v.FS != "NTFS" {
		t.Fatalf("volume is %s", v.FS)
	}
	for path, want := range map[string]struct {
		target   string
		dir      bool
		junction bool
		relative bool
	}{
		"meta/links/flink":   {target: "target.txt", relative: true},
		"meta/links/dlink":   {target: `..\ads`, dir: true, relative: true},
		"meta/links/junc":    {target: `N:\meta\ads`, dir: true, junction: true},
		"meta/links/abslink": {target: `C:\Windows\win.ini`},
	} {
		e := entryOf(t, v, path)
		if !e.Symlink || e.ReparseTag == 0 || e.LinkTarget != want.target || e.IsDir != want.dir || e.Size != 0 {
			t.Errorf("%s: %+v", path, e)
		}
		l, ok := ParseNTFSLink(e.Reparse)
		if !ok || l.Junction != want.junction || l.Relative != want.relative {
			t.Errorf("%s: reparse data read as %+v (%v)", path, l, ok)
		}
		if NTFSSkipReason(e) != "" {
			t.Errorf("%s: a link is refused: %s", path, NTFSSkipReason(e))
		}
	}
	if e := entryOf(t, v, "meta/efs/secret.txt"); e.Attrs&attrEncrypted == 0 || NTFSSkipReason(e) != EFSReason {
		t.Errorf("EFS file: attributes %#x, reason %q", e.Attrs, NTFSSkipReason(e))
	}
	if e := entryOf(t, v, "meta/sparse/sparse.bin"); e.Attrs&attrSparse == 0 || e.Size != 4<<20 {
		t.Errorf("sparse file: attributes %#x, size %d", e.Attrs, e.Size)
	}
	for _, p := range []string{"meta/comp/compfile.txt", "meta/comp/compdir"} {
		if e := entryOf(t, v, p); e.Attrs&attrCompressed == 0 {
			t.Errorf("%s: attributes %#x lack compressed", p, e.Attrs)
		}
	}
	if e := entryOf(t, v, "meta/comp/compdir/plainfile.txt"); e.Attrs&attrCompressed != 0 {
		t.Errorf("a file in a compressed folder, not compressed itself, is listed as compressed")
	}
	for p, bits := range map[string]uint32{
		"meta/attrs/ro.txt": attrReadOnly, "meta/attrs/hid.txt": attrHidden, "meta/attrs/sys.txt": attrSystem | attrHidden,
		"meta/attrs/noidx.txt": attrNotIndexed, "meta/attrs/hidden_dir": attrHidden, "meta/attrs/ro_dir": attrReadOnly,
	} {
		if e := entryOf(t, v, p); e.Attrs&bits != bits {
			t.Errorf("%s: attributes %#x lack %#x", p, e.Attrs, bits)
		}
	}
	if e := entryOf(t, v, "meta/attrs/noarch.txt"); e.Attrs&attrArchive != 0 {
		t.Errorf("noarch.txt has the archive attribute")
	}
	if e := entryOf(t, v, "meta/ads/withads.txt"); len(e.Streams) != 3 {
		t.Errorf("withads.txt has %d streams, want 3", len(e.Streams))
	}
	if e := entryOf(t, v, "meta/ads/dirads"); !e.IsDir || len(e.Streams) != 1 {
		t.Errorf("dirads: %+v", e)
	}
	if e := entryOf(t, v, "meta/acl/prot.txt"); e.SecurityID == 0 {
		t.Errorf("prot.txt has no security descriptor")
	}
	// 2001-02-03 04:05:06 in the maker's time zone.
	if e := entryOf(t, v, "meta/times/old.txt"); UnixSeconds(e.Created) < 981100000 || UnixSeconds(e.Created) > 981300000 {
		t.Errorf("old.txt created %d", UnixSeconds(e.Created))
	}
}

// Extracting the volume: an EFS file is refused with its reason and not
// written, links are made (or left out with the reason where this system
// cannot make them), a sparse file keeps its content.
func TestNTFSMetaExtract(t *testing.T) {
	vols := loadMetaFixture(t)
	v := &vols[0]
	dest := t.TempDir()
	var picks []Pick
	for _, e := range PickEntries(v.Entries, "meta") {
		picks = append(picks, Pick{Vol: v, Entry: e, Dest: filepath.Join(dest, filepath.FromSlash(e.Path))})
	}
	// A folder gets its permissions before what is in it: they reach that too.
	var order []string
	setSecurity = func(dest string, sd []byte, c MetaChoices, isLink bool) (bool, bool, error) {
		order = append(order, dest)
		return osSetSecurity(dest, sd, c, isLink)
	}
	defer func() { setSecurity = osSetSecurity }()
	res, err := Extract(picks, ExtractOptions{Overwrite: false, Times: true, Verify: true, Meta: AllMeta()}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(order) < 8 {
		t.Errorf("permissions set on %d files and folders only", len(order))
	}
	for i, p := range order {
		for _, later := range order[i+1:] {
			if strings.HasPrefix(p, later+string(filepath.Separator)) {
				t.Errorf("permissions set on %s before those of the folder %s", p, later)
			}
		}
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0], "secret.txt") || !strings.Contains(res.Failed[0], EFSReason) {
		t.Errorf("failed: %v", res.Failed)
	}
	if _, err := os.Stat(filepath.Join(dest, "meta", "efs", "secret.txt")); err == nil {
		t.Error("the encrypted file was written")
	}
	for _, p := range []string{"meta/plain/hello.txt", "meta/sparse/sparse.bin", "meta/comp/compfile.txt", "meta/ads/withads.txt"} {
		want := entryOf(t, *v, p)
		fi, err := os.Stat(filepath.Join(dest, filepath.FromSlash(p)))
		if err != nil || uint64(fi.Size()) != want.Size {
			t.Errorf("%s: %v, %v", p, fi, err)
		}
	}
	if res.Verified < 8 {
		t.Errorf("%d files verified", res.Verified)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// Here a relative symbolic link is made as one, a junction and a link to
	// a path of the Windows computer are left out with the reason.
	if got, err := os.Readlink(filepath.Join(dest, "meta", "links", "flink")); err != nil || got != "target.txt" {
		t.Errorf("flink: %q, %v", got, err)
	}
	if got, err := os.Readlink(filepath.Join(dest, "meta", "links", "dlink")); err != nil || got != "../ads" {
		t.Errorf("dlink: %q, %v", got, err)
	}
	if len(res.Skipped) != 2 {
		t.Errorf("skipped: %v", res.Skipped)
	}
	for _, s := range res.Skipped {
		if !strings.Contains(s, "junc") && !strings.Contains(s, "abslink") {
			t.Errorf("skipped %s", s)
		}
	}
}
