package pbscommon

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// extractSome is extractWith for a selection, and with the reader given.
func extractSome(t *testing.T, pr *PXARReader, includes []string, dest string, parallel bool, kinds OverwriteKinds) ([]PXARExtractedFile, error) {
	t.Helper()
	rw, err := (RestoreChoices{Overwrite: kinds}).OverwriteRewriter(pr, includes, func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) })
	if err != nil {
		t.Fatal(err)
	}
	if parallel {
		return pr.ExtractWithRewriterParallel(rw, includes, kinds.Any(), 3)
	}
	return pr.ExtractWithRewriter(rw, includes, kinds.Any())
}

// A link at the destination whose name is here that of a folder of the backup,
// but not the same name: nothing goes through it, whole or with only a file
// below it selected. One of the very same name is followed.
func TestLinkThereUnderAnotherCase(t *testing.T) {
	if !oneName(t, t.TempDir(), "Abcde", "abcde") {
		t.Skip("names that differ in case are two here")
	}
	archive := caseArchive(t, []caseEntry{{name: "above/folder/below/inside"}, {name: "above/folder/inside"}})
	for _, link := range []string{"Folder", "folder"} {
		for _, includes := range [][]string{nil, {"above/folder/below/inside"}} {
			for _, parallel := range []bool{false, true} {
				for _, kinds := range []OverwriteKinds{{}, {Symlinks: true}, OverwriteAll()} {
					dest, outside := t.TempDir(), t.TempDir()
					if err := os.Mkdir(filepath.Join(dest, "above"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(outside, filepath.Join(dest, "above", link)); err != nil {
						t.Skipf("no symbolic links here: %v", err)
					}
					if link == "Folder" { // something an entry could be taken for
						writeFiles(t, outside, map[string]string{"below/inside": "mine"})
					}
					// Windows does not follow a link from one share to another
					// unless told to (fsutil behavior set SymlinkEvaluation).
					// Windows 7 writes through such a link on a share, but does not
					// rename there: the probe does both, as a restore does.
					probe := filepath.Join(dest, "above", link, "probe")
					followed := os.WriteFile(probe+".part", nil, 0o644)
					if followed == nil {
						followed = os.Rename(probe+".part", probe)
					}
					_ = os.Remove(probe + ".part")
					_ = os.Remove(probe)
					files, err := extractSome(t, NewPXARReader(archive), includes, dest, parallel, kinds)
					if err != nil {
						t.Fatal(err)
					}
					b, _ := os.ReadFile(filepath.Join(outside, "below", "inside"))
					failed := failedNames(files)
					if link == "folder" && followed != nil {
						t.Logf("the system does not follow the link: %v", followed)
						// Windows 7 makes folders through it all the same; no file
						// may end up there, nor a temporary one be left.
						var there []string
						_ = filepath.WalkDir(outside, func(p string, d os.DirEntry, err error) error {
							if err == nil && !d.IsDir() {
								there = append(there, p)
							}
							return nil
						})
						if len(there) != 0 || !strings.Contains(failed, "inside") {
							t.Errorf("a link not followed, %q parallel=%v %+v: files %q there, failed %q", includes, parallel, kinds, there, failed)
						}
						continue
					}
					if link == "folder" {
						if string(b) != "in above/folder/below/inside" || failed != "" {
							var why []string
							for _, f := range files {
								if f.Skipped {
									why = append(why, f.SkipReason())
								}
							}
							t.Errorf("the same name, %q parallel=%v %+v: holds %q, failed %q: %q", includes, parallel, kinds, b, failed, why)
						}
						continue
					}
					if string(b) != "mine" || dirNames(t, outside) != "below" || !strings.Contains(failed, "inside") {
						t.Errorf("%q parallel=%v %+v: the link leads to %q with %q, failed %q", includes, parallel, kinds, dirNames(t, outside), b, failed)
					}
				}
			}
		}
	}
}

// An archive made to write through a link it holds itself, by an entry whose
// name has a separator in it: nothing goes there, and the rest is restored.
func TestEntryNamedThroughALink(t *testing.T) {
	for _, sep := range []string{"/", `\`} {
		for name, entries := range map[string][]caseEntry{
			"hard link before": {{name: "0other"}, {name: "AbcdeXevil", hard: "0other"}, {name: "Abcde", link: "OUT"}},
			"hard link after":  {{name: "0other"}, {name: "Abcde", link: "OUT"}, {name: "AbcdeXevil", hard: "0other"}},
			"link after":       {{name: "Abcde", link: "OUT"}, {name: "AbcdeXevil", link: "nothing"}},
			"file after":       {{name: "Abcde", link: "OUT"}, {name: "AbcdeXevil"}},
		} {
			for _, parallel := range []bool{false, true} {
				outside := t.TempDir()
				es := append([]caseEntry{}, entries...)
				for i := range es {
					if es[i].link == "OUT" {
						es[i].link = outside
					}
				}
				archive := bytes.ReplaceAll(caseArchive(t, es), []byte("AbcdeXevil"), []byte("Abcde"+sep+"evil"))
				dest := t.TempDir()
				_, err := extractSome(t, NewPXARReader(archive), nil, dest, parallel, OverwriteAll())
				if got := dirNames(t, outside); got != "" {
					t.Errorf("%s, %q, parallel=%v: written outside: %s", name, sep, parallel, got)
				}
				if err != nil {
					t.Errorf("%s, %q, parallel=%v: %v", name, sep, parallel, err)
				}
				if b, err := os.ReadFile(filepath.Join(dest, "0other")); es[0].name == "0other" && (err != nil || string(b) != "in 0other") {
					t.Errorf("%s, %q, parallel=%v: the ordinary file holds %q (%v)", name, sep, parallel, b, err)
				}
			}
		}
	}
}

// A name Windows does not allow leaves nothing at the destination, least of all
// an empty file in the place of another entry.
func TestColonInAName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a name like any other here")
	}
	archive := bytes.ReplaceAll(caseArchive(t, []caseEntry{{name: "AbcdeXstream"}, {name: "abcde"}, {name: "BuildXa/inside"}}),
		[]byte("AbcdeXstream"), []byte("Abcde:stream"))
	archive = bytes.ReplaceAll(archive, []byte("BuildXa"), []byte("Build:a"))
	for _, parallel := range []bool{false, true} {
		for _, kinds := range []OverwriteKinds{{}, OverwriteAll()} {
			dest := t.TempDir()
			files, err := extractSome(t, NewPXARReader(archive), nil, dest, parallel, kinds)
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(filepath.Join(dest, "abcde")); err != nil || string(b) != "in abcde" || dirNames(t, dest) != "abcde" {
				t.Errorf("parallel=%v %+v: abcde holds %q (%v), there: %s", parallel, kinds, b, err, dirNames(t, dest))
			}
			if got := failedNames(files); got != "Abcde:stream Build:a inside" {
				t.Errorf("parallel=%v %+v: failed %s", parallel, kinds, got)
			}
		}
	}
}

// So does a name with a backslash, which would lead into a folder of its own, or
// through a link.
func TestBackslashInAName(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("a name like any other here")
	}
	archive := bytes.ReplaceAll(caseArchive(t, []caseEntry{{name: "folderXevil"}, {name: "BuildXa/inside"}, {name: "plain"}}), []byte("folderXevil"), []byte(`folder\evil`))
	archive = bytes.ReplaceAll(archive, []byte("BuildXa"), []byte(`Build\a`))
	for _, parallel := range []bool{false, true} {
		dest, outside := t.TempDir(), t.TempDir()
		want := "plain"
		if os.Symlink(outside, filepath.Join(dest, "Folder")) == nil {
			want = "Folder plain"
		}
		files, err := extractSome(t, NewPXARReader(archive), nil, dest, parallel, OverwriteAll())
		if err != nil {
			t.Fatal(err)
		}
		if got := dirNames(t, dest); got != want || dirNames(t, outside) != "" {
			t.Errorf("parallel=%v: there: %s, behind the link: %s", parallel, got, dirNames(t, outside))
		}
		n := 0
		for _, f := range files {
			if f.Skipped && strings.Contains(f.SkipReason(), "backslash") {
				n++
			}
		}
		if n != 3 {
			t.Errorf("parallel=%v: %d reported, want 3: %+v", parallel, n, files)
		}
	}
}

// failsOnce fails one read, the n-th.
type failsOnce struct {
	io.ReaderAt
	n atomic.Int64
}

func (f *failsOnce) ReadAt(b []byte, off int64) (int, error) {
	if f.n.Add(-1) == 0 {
		return 0, errors.New("this read fails")
	}
	return f.ReaderAt.ReadAt(b, off)
}

// A walk of the selected parts that fails on the way is followed by one of the
// whole archive. What the first one wrote is not "already there" for the second:
// it is in the result as restored, so that its details are put back, and a
// folder it made gets its time.
func TestSecondWalkAfterAFailedOne(t *testing.T) {
	src := t.TempDir()
	writeFiles(t, src, map[string]string{"one/a": "in a", "one/b": "in b", "one/sub/c": "in c", "two/d": "in d", "three/e": "in e"})
	archive, _ := writeTestArchive(t, src, false)
	includes := []string{"one", "two/d"}
	for _, parallel := range []bool{false, true} {
		t.Run(fmt.Sprintf("parallel=%v", parallel), func(t *testing.T) { secondWalk(t, archive, includes, parallel) })
	}
}

func secondWalk(t *testing.T, archive []byte, includes []string, parallel bool) {
	again := 0
	for n := 1; ; n++ {
		ra := &failsOnce{ReaderAt: bytes.NewReader(archive)}
		ra.n.Store(int64(n))
		dest := t.TempDir()
		pr := NewPXARReaderAt(ra, int64(len(archive)))
		files, err := extractSome(t, pr, includes, dest, parallel, OverwriteKinds{})
		if ra.n.Load() > 0 {
			break // fewer reads than that
		}
		if err != nil {
			continue // the second walk met it
		}
		if !startedAgain(pr) {
			continue // a worker met it, or the look at the index
		}
		again++
		got := 0
		for _, f := range files {
			if f.Skipped {
				t.Errorf("read %d: %s: %s", n, f.Path, f.SkipReason())
			} else if !f.IsDir {
				got++
			} else if f.Existed || f.KeepOwnTime && filepath.Base(f.Path) == "one" {
				t.Errorf("read %d: the folder %s counts as there before", n, f.Path)
			}
		}
		if got != 4 {
			t.Errorf("read %d: %d files in the result", n, got)
		}
	}
	if again == 0 {
		t.Error("no walk started again: nothing was tested")
	}
}
