package tui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

// textVolume is a volume whose files each hold "in " and their path.
type textVolume struct{ imagefs.Volume }

type textFile struct{ *strings.Reader }

func (textFile) Extents() [][2]int64 { return nil }

func (textVolume) Open(e imagefs.Entry) (imagefs.FileReader, error) {
	return textFile{strings.NewReader("in " + e.Path)}, nil
}

func textPicks(dest string, entries ...imagefs.Entry) []imagefs.Pick {
	v := &imagefs.ImageVolume{Display: "Partition 1", FS: "ext4", Vol: textVolume{}}
	var picks []imagefs.Pick
	for i, e := range entries {
		e.Record = uint64(i)
		if !e.IsDir && !e.Symlink {
			e.Size = uint64(len("in " + e.Path))
		}
		picks = append(picks, imagefs.Pick{Vol: v, Entry: e, Dest: filepath.Join(dest, filepath.FromSlash(e.Path))})
	}
	return picks
}

func stored(t *testing.T, dir string) string {
	t.Helper()
	l, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range l {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			b = []byte("folder")
		}
		out = append(out, e.Name()+"="+string(b))
	}
	sort.Strings(out)
	return strings.Join(out, "|")
}

// A link that cannot be made leaves the file that is at its place, and a folder
// there is never replaced.
func TestImageLinkThatCannotBeMadeLeavesWhatIsThere(t *testing.T) {
	dest := t.TempDir()
	for _, d := range []string{"folder", "empty"} {
		if err := os.Mkdir(filepath.Join(dest, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for n, s := range map[string]string{"link": "mine", "folder/in": "mine"} {
		if err := os.WriteFile(filepath.Join(dest, n), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const bad = "no\x00target" // no system makes a link to this
	res, err := imagefs.Extract(textPicks(dest,
		imagefs.Entry{Path: "link", Symlink: true, LinkTarget: bad},
		imagefs.Entry{Path: "folder", Symlink: true, LinkTarget: "x"},
		imagefs.Entry{Path: "empty", Symlink: true, LinkTarget: "x"},
	), imagefs.ExtractOptions{Overwrite: true}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored(t, dest); got != "empty=folder|folder=folder|link=mine" || len(res.Failed) != 3 {
		t.Errorf("%s, failed %q", got, res.Failed)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "folder", "in")); err != nil || string(b) != "mine" {
		t.Errorf("the file in the folder: %q %v", b, err)
	}
}

// Files of a Linux volume whose names are one name on Windows, or another
// file's short (8.3) name, are each written or reported, as a folder restore
// does.
func TestImageNamesThatAreOneOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("names differ here")
	}
	for _, overwrite := range []bool{false, true} {
		dest := t.TempDir()
		if err := os.Mkdir(filepath.Join(dest, "Program Files"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dest, "longfilename.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dest, "LONGFI~1.TXT")); err != nil {
			t.Skip("Windows gives no short names on this volume")
		}
		if err := os.Remove(filepath.Join(dest, "longfilename.txt")); err != nil {
			t.Fatal(err)
		}
		res, err := imagefs.Extract(textPicks(dest,
			imagefs.Entry{Path: "progra~1", IsDir: true},
			imagefs.Entry{Path: "progra~1/a.txt"},
			imagefs.Entry{Path: "a.txt"},
			imagefs.Entry{Path: "A.txt"},
			imagefs.Entry{Path: "longfilename.txt"},
			imagefs.Entry{Path: "longfi~1.txt"},
		), imagefs.ExtractOptions{Overwrite: overwrite, Verify: true}, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(res.Failed, "\n"), "could not be taken away") {
			t.Skip("this account may not change short names")
		}
		if got := stored(t, dest); got != "Program Files=folder|a.txt=in a.txt|longfilename.txt=in longfilename.txt|longfi~1.txt=in longfi~1.txt" {
			t.Errorf("overwrite=%v: %s", overwrite, got)
		}
		if got := stored(t, filepath.Join(dest, "Program Files")); got != "" {
			t.Errorf("overwrite=%v: in Program Files: %s", overwrite, got)
		}
		if res.Files != 3 || res.Verified != 3 || res.Kept != 0 || len(res.Failed) != 3 {
			t.Errorf("overwrite=%v: %+v", overwrite, res)
		}
	}
}

// failingVolume cannot read the file called Broken.
type failingVolume struct{ textVolume }

type failingFile struct{ textFile }

func (failingFile) ReadAt([]byte, int64) (int, error) { return 0, errors.New("not readable") }

func (v failingVolume) Open(e imagefs.Entry) (imagefs.FileReader, error) {
	if e.Path == "Broken" {
		return failingFile{textFile{strings.NewReader("x")}}, nil
	}
	return v.textVolume.Open(e)
}

// Names that differ only in case are each written or reported on every system,
// nothing goes through a link that is there under such a name, and a file that
// could not be read does not keep the name from the next.
func TestImageNamesInCase(t *testing.T) {
	probe := t.TempDir()
	if err := os.WriteFile(filepath.Join(probe, "q"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Lstat(filepath.Join(probe, "Q"))
	one := err == nil
	for _, overwrite := range []bool{false, true} {
		dest, outside := t.TempDir(), t.TempDir()
		linked := os.Symlink(outside, filepath.Join(dest, "Folder")) == nil
		picks := textPicks(dest,
			imagefs.Entry{Path: "a.txt"}, imagefs.Entry{Path: "A.txt"},
			imagefs.Entry{Path: "Broken"}, imagefs.Entry{Path: "broken"},
			imagefs.Entry{Path: "folder", IsDir: true}, imagefs.Entry{Path: "folder/in"},
		)
		picks[0].Vol.Vol = failingVolume{}
		res, err := imagefs.Extract(picks, imagefs.ExtractOptions{Overwrite: overwrite}, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		want := 1 // Broken
		if one {
			want++ // A.txt
			if linked {
				want += 2 // the folder and what is in it
			}
		}
		if len(res.Failed) != want {
			t.Errorf("overwrite=%v: %d failed, want %d: %q", overwrite, len(res.Failed), want, res.Failed)
		}
		for _, n := range []string{"a.txt", "broken"} {
			if b, err := os.ReadFile(filepath.Join(dest, n)); err != nil || string(b) != "in "+n {
				t.Errorf("overwrite=%v: %s holds %q (%v)", overwrite, n, b, err)
			}
		}
		if got := stored(t, outside); got != "" {
			t.Errorf("overwrite=%v: written through the link: %s", overwrite, got)
		}
	}
}

// Only the chosen kinds replace what is there, as in a folder restore.
func TestImageOverwriteKinds(t *testing.T) {
	probe := t.TempDir()
	if err := os.Symlink("x", filepath.Join(probe, "l")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	for _, k := range []pbscommon.OverwriteKinds{{}, {Files: true}, {Symlinks: true}, {Hardlinks: true}, pbscommon.OverwriteAll()} {
		dest := t.TempDir()
		for _, n := range []string{"file", "link"} {
			if err := os.WriteFile(filepath.Join(dest, n), []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		p := textPicks(dest, imagefs.Entry{Path: "file"}, imagefs.Entry{Path: "link", Symlink: true, LinkTarget: "file"})
		vol := *p[0].Vol
		vol.Entries = []imagefs.Entry{p[0].Entry, p[1].Entry}
		job := RestoreJob{Dest: dest, Includes: []string{vol.Display}}
		job.Choices.Overwrite = k
		if _, err := extractImage([]imagefs.ImageVolume{vol}, job, nil); err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(dest, vol.Display)
		// The job puts the volume's folder in between: a second run meets what
		// the first wrote there, changed in the meantime.
		if err := os.WriteFile(filepath.Join(root, "file"), []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "link"), []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := extractImage([]imagefs.ImageVolume{vol}, job, nil); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(root, "file"))
		if err != nil || (string(b) == "in file") != k.AllowFiles() {
			t.Errorf("%+v: the file holds %q (%v)", k, b, err)
		}
		fi, err := os.Lstat(filepath.Join(root, "link"))
		if err != nil || (fi.Mode()&os.ModeSymlink != 0) != k.AllowLinks() {
			t.Errorf("%+v: the link is %v (%v)", k, fi, err)
		}
	}
}
