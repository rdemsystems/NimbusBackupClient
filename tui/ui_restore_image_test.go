package tui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

const (
	demoVolEFI = "Partition 1 - EFI (FAT32, 104.9 MB)"
	demoVolWin = "Partition 2 - Windows (NTFS, 127.3 GB)"
)

// openDemoDiskImage goes to the file step of the demo's disk image backup.
func openDemoDiskImage(h *harness) {
	h.typ('6')
	h.waitFor("host/DESKTOP-01-disk")
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("disk image")
	time.Sleep(300 * time.Millisecond)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Partition 2")
}

// tick ticks paths of the file tree, as Space does.
func tick(h *harness, paths ...string) {
	h.onUI(func() {
		r := h.a.rs
		r.mu.Lock()
		for _, p := range paths {
			r.selected[p] = true
		}
		r.mu.Unlock()
		r.refreshLabels()
		r.refreshInfo()
	})
}

// A disk image snapshot opens as one folder for each partition; ticked files
// are restored into a folder.
func TestRestoreFilesFromADiskImage(t *testing.T) {
	be := &recordingBackend{demoBackend: newDemoBackend(), jobs: make(chan RestoreJob, 2)}
	h := newHarnessWith(t, be, 140, 46)
	openDemoDiskImage(h)
	s := h.screen()
	for _, want := range []string{demoVolEFI, demoVolWin, "Nothing ticked"} {
		if !strings.Contains(s, want) {
			t.Errorf("the tree lacks %q:\n%s", want, s)
		}
	}

	tick(h, demoVolWin+"/Users/mick/notes.txt")
	h.waitFor("1 item(s) ticked")
	h.key(tcell.KeyPgDn, 0)
	h.waitFor("Put the files")
	if !strings.Contains(h.screen(), "never back over the disk") {
		t.Errorf("the destination step does not say a disk image cannot go in place:\n%s", h.screen())
	}

	// In place is refused before anything starts.
	h.onUI(func() {
		h.a.rs.opt.where = whereInPlace
		h.a.rs.rebuildDest()
		h.a.rs.start()
	})
	h.waitFor("A disk image cannot be put")
	h.key(tcell.KeyEnter, 0)
	select {
	case j := <-be.jobs:
		t.Fatalf("an in place restore of a disk image started: %+v", j)
	case <-time.After(200 * time.Millisecond):
	}

	h.onUI(func() {
		h.a.rs.opt.where = whereKeepTree
		h.a.rs.rebuildDest()
		h.a.rs.dest.SetText(t.TempDir())
		h.a.rs.start()
	})
	select {
	case j := <-be.jobs:
		if len(j.Includes) != 1 || j.Includes[0] != demoVolWin+"/Users/mick/notes.txt" || j.InPlace {
			t.Fatalf("job %+v", j)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no restore started")
	}
	h.waitFor("Restore finished")
}

// An encrypted disk image asks for the key's passphrase like a folder backup.
type encryptedImages struct{ *demoBackend }

func (b encryptedImages) RestoreSnapshots(serverID string, g Group) ([]SnapshotInfo, error) {
	snaps, err := b.demoBackend.RestoreSnapshots(serverID, g)
	for i := range snaps {
		snaps[i].Encrypted = true
	}
	return snaps, err
}

func TestEncryptedDiskImageAsksForThePassphrase(t *testing.T) {
	h := newHarnessWith(t, encryptedImages{newDemoBackend()}, 140, 46)
	h.typ('6')
	h.waitFor("host/DESKTOP-01-disk")
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyDown, 0)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("disk image")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Enter the passphrase")
	h.typeText(demoPassphrase)
	h.key(tcell.KeyTab, 0)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Partition 2")
	h.typ('a')
	h.waitFor("the whole partition")
}

// A snapshot with neither files nor a disk image is still refused.
type emptySnapshots struct{ *demoBackend }

func (b emptySnapshots) RestoreSnapshots(serverID string, g Group) ([]SnapshotInfo, error) {
	return []SnapshotInfo{{Type: g.Type, BackupID: g.ID, Time: g.Latest}}, nil
}

func TestRestoreRefusesASnapshotWithNothingToBrowse(t *testing.T) {
	h := newHarnessWith(t, emptySnapshots{newDemoBackend()}, 130, 40)
	h.typ('6')
	h.waitFor("host/DESKTOP-01")
	h.key(tcell.KeyEnter, 0)
	h.waitFor("Taken")
	time.Sleep(300 * time.Millisecond)
	h.key(tcell.KeyEnter, 0)
	h.waitFor("no files to browse")
}

func TestManifestToInfoFindsDiskImages(t *testing.T) {
	s := manifestToInfo(pbscommon.BackupManifest{BackupType: "host", BackupID: "pc", Files: []pbscommon.File{
		{Filename: "drive-sata1.img.fidx"}, {Filename: "drive-sata0.img.fidx"}, {Filename: "index.json.blob"},
	}})
	if !s.isImage() || len(s.Images) != 2 || s.Images[0] != "drive-sata0.img.fidx" {
		t.Errorf("a machine backup is not seen as one: %+v", s)
	}
	f := manifestToInfo(pbscommon.BackupManifest{Files: []pbscommon.File{{Filename: "docs.pxar.didx"}}})
	if f.isImage() {
		t.Errorf("a folder backup is seen as a disk image: %+v", f)
	}
	s.Archives = []string{"docs.pxar.didx"}
	if s.isImage() {
		t.Error("a snapshot with a folder archive is browsed as files")
	}
}

// The real file systems: the fixture disk of gui/imagefs (an NTFS and a FAT32
// partition) listed, ticked and restored as the window does.
func TestExtractFromADiskImageFixture(t *testing.T) {
	dir := filepath.Join("..", "gui", "imagefs", "testdata")
	f, err := os.Open(filepath.Join(dir, "gpt-ntfs-fat32.vhd.gz"))
	if err != nil {
		t.Skip("the fixture of gui/imagefs is not here: ", err)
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
	disks := []imagefs.Disk{{Name: "drive-scsi0.img.fidx", R: bytes.NewReader(raw), Size: int64(len(raw)) - 512}}
	vols, _, err := imagefs.OpenVolumes(disks, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	items := imageItems(vols)
	if len(items) == 0 || !items[0].Dir || !strings.HasPrefix(items[0].Path, "Partition 1") {
		t.Fatalf("the listing starts with %+v", items[:1])
	}
	for _, it := range items {
		if parentOf(it.Path) == "" && !it.Dir {
			t.Fatalf("a file at the top of the tree: %+v", it)
		}
	}

	type want struct {
		Path   string `json:"path"`
		IsDir  bool   `json:"isDir"`
		SHA256 string `json:"sha256"`
	}
	exp, err := os.ReadFile(filepath.Join(dir, "gpt-ntfs-fat32.expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var wants []want
	if err := json.Unmarshal(bytes.TrimPrefix(exp, []byte("\xef\xbb\xbf")), &wants); err != nil {
		t.Fatal(err)
	}
	var hello want
	for _, w := range wants {
		if w.Path == "hello.txt" {
			hello = w
		}
	}
	if hello.Path == "" {
		t.Fatal("hello.txt is not in the fixture's list")
	}
	ntfs := vols[0].Display

	check := func(dest, rel string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dest, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != hello.SHA256 {
			t.Errorf("%s: contents differ", rel)
		}
	}

	// Keeping the tree: the volume's folder is made.
	dest := t.TempDir()
	res, err := extractImage(vols, RestoreJob{Includes: []string{ntfs + "/hello.txt"}, Dest: dest, Verify: true}, nil)
	if err != nil || res.Files != 1 || res.Verified != 1 {
		t.Fatalf("restore: %+v, %v", res, err)
	}
	check(dest, ntfs+"/hello.txt")
	if res.Note != "" {
		t.Errorf("nothing failed, yet the note says %q", res.Note)
	}

	// Flat: the file straight in the folder; a second run keeps it.
	dest = t.TempDir()
	job := RestoreJob{Includes: []string{ntfs + "/hello.txt"}, Dest: dest, Flat: true}
	if res, err = extractImage(vols, job, nil); err != nil || res.Files != 1 {
		t.Fatalf("flat restore: %+v, %v", res, err)
	}
	check(dest, "hello.txt")
	if res, err = extractImage(vols, job, nil); err != nil || res.Files != 0 || res.Kept != 1 {
		t.Fatalf("second restore: %+v, %v", res, err)
	}

	// A whole partition, and a name that is nowhere.
	dest = t.TempDir()
	if res, err = extractImage(vols, RestoreJob{Includes: []string{ntfs}, Dest: dest}, nil); err != nil || res.Files < 2 || res.Folders == 0 {
		t.Fatalf("whole partition: %+v, %v", res, err)
	}
	if _, err = extractImage(vols, RestoreJob{Includes: []string{"Partition 9 - nowhere"}, Dest: dest}, nil); err == nil {
		t.Error("a restore that matches nothing is not reported")
	}
}
