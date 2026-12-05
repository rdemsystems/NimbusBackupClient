package imagefs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVolumeName(t *testing.T) {
	p := Partition{Number: 3, Size: 127300000000}
	if got, want := VolumeName(p, "Win/dows:", "NTFS", 1, 1), "Partition 3 - Win_dows_ (NTFS, 127.3 GB)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got, want := VolumeName(Partition{Number: 0, Size: 5000}, "", "ext4", 2, 2), "Disk 2 Whole disk (ext4, 5.0 kB)"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestWithoutSystemFoldersAndPickEntries(t *testing.T) {
	entries := []Entry{
		{Path: ".pbs_snapshot_1.cow"},
		{Path: "Documents", IsDir: true},
		{Path: "Documents/a.txt"},
		{Path: "Documents2", IsDir: true},
		{Path: "System Volume Information", IsDir: true},
		{Path: "System Volume Information/x"},
	}
	kept := WithoutSystemFolders(append([]Entry(nil), entries...))
	if len(kept) != 3 {
		t.Fatalf("kept %d entries: %+v", len(kept), kept)
	}
	got := PickEntries(kept, "Documents")
	if len(got) != 2 || got[0].Path != "Documents" || got[1].Path != "Documents/a.txt" {
		t.Errorf("PickEntries(Documents) = %+v", got)
	}
	if got := PickEntries(kept, ""); len(got) != len(kept) {
		t.Errorf("PickEntries(\"\") = %d entries", len(got))
	}
	if got := PickEntries(kept, "nothing"); len(got) != 0 {
		t.Errorf("PickEntries(nothing) = %+v", got)
	}
}

// The fixture disk (an NTFS and a FAT32 partition) opens as volumes, and
// picked files and a folder come out byte for byte, with their times.
func TestOpenVolumesAndExtract(t *testing.T) {
	r, size := loadFixture(t)
	prefetch := 0
	disks := []Disk{{Name: "drive-scsi0.img.fidx", R: r, Size: size, SetPrefetch: func(bool) { prefetch++ }}}
	vols, _, err := OpenVolumes(disks, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(vols) != 2 {
		t.Fatalf("%d volumes: %+v", len(vols), vols)
	}
	if v := vols[0]; !strings.HasPrefix(v.Display, "Partition 1") || !strings.Contains(v.Display, "NTFS") || len(v.Entries) == 0 {
		t.Errorf("volume 1: %q, %d entries", v.Display, len(v.Entries))
	}
	if !strings.Contains(vols[1].Display, "FAT32") {
		t.Errorf("volume 2: %q", vols[1].Display)
	}
	if prefetch == 0 {
		t.Errorf("read-ahead was not switched off for the FAT volume")
	}

	raw, err := os.ReadFile("testdata/gpt-ntfs-fat32.expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var want []expected
	if err := json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &want); err != nil {
		t.Fatal(err)
	}

	dest := t.TempDir()
	v := &vols[0]
	var picks []Pick
	for _, rel := range []string{"hello.txt", "docs"} {
		for _, e := range PickEntries(v.Entries, rel) {
			picks = append(picks, Pick{Vol: v, Entry: e, Dest: filepath.Join(dest, filepath.FromSlash(e.Path))})
		}
	}
	var seen []string
	res, err := Extract(picks, ExtractOptions{Times: true, Verify: true}, nil, func(p string) { seen = append(seen, p) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 || res.Files == 0 || res.Folders == 0 || res.Verified != res.Files || len(seen) != len(picks) {
		t.Fatalf("result %+v, %d seen of %d", res, len(seen), len(picks))
	}
	checked := 0
	for _, w := range want {
		if w.IsDir || (w.Path != "hello.txt" && !strings.HasPrefix(w.Path, "docs/")) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(w.Path)))
		if err != nil {
			t.Errorf("%s: %v", w.Path, err)
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != w.SHA256 {
			t.Errorf("%s: contents differ", w.Path)
		}
		if st, err := os.Stat(filepath.Join(dest, filepath.FromSlash(w.Path))); err == nil && st.ModTime().Unix() != UnixSeconds(w.MTime) {
			t.Errorf("%s: time %v, want %d", w.Path, st.ModTime().Unix(), UnixSeconds(w.MTime))
		}
		checked++
	}
	if checked == 0 {
		t.Fatal("no file was checked")
	}

	// Again: what is there is kept, until Overwrite.
	res, err = Extract(picks, ExtractOptions{}, nil, nil, nil)
	if err != nil || res.Files != 0 || res.Kept == 0 {
		t.Errorf("second run %+v, %v", res, err)
	}
	res, err = Extract(picks, ExtractOptions{Overwrite: true}, nil, nil, nil)
	if err != nil || res.Files == 0 || res.Kept != 0 {
		t.Errorf("overwrite run %+v, %v", res, err)
	}

	// Stopped: nothing more is written.
	res, err = Extract(picks, ExtractOptions{Overwrite: true}, func() bool { return true }, nil, nil)
	if err != ErrCancelled || res.Files != 0 {
		t.Errorf("cancelled run %+v, %v", res, err)
	}
}
