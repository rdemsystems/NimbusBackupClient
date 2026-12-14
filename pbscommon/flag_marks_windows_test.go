//go:build windows

package pbscommon

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// A restore whose details pass marks the files it left right ends with the
// same attributes, on every file and folder, as one whose last pass goes over
// all of them, and both as the source; the marks leave the last pass only the
// files it is needed for.
func TestFlagMarksSameAttributesAsTheFullPass(t *testing.T) {
	src := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const (
		ro, hid, sys, arc = windows.FILE_ATTRIBUTE_READONLY, windows.FILE_ATTRIBUTE_HIDDEN, windows.FILE_ATTRIBUTE_SYSTEM, windows.FILE_ATTRIBUTE_ARCHIVE
		normal            = windows.FILE_ATTRIBUTE_NORMAL
	)
	attrs := []uint32{arc, normal, ro, hid, sys, ro | arc, hid | sys, hid | arc, ro | hid | sys | arc, windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED | arc}
	sddls := []string{"", "", "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;WD)", "D:(A;;FR;;;BG)"}
	setSDDL := func(p, sddl string) {
		t.Helper()
		sd, err := windows.SecurityDescriptorFromString(sddl)
		must(err)
		dacl, _, err := sd.DACL()
		must(err)
		si := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
		if sddl[:3] == "D:P" {
			si |= windows.PROTECTED_DACL_SECURITY_INFORMATION
		}
		must(windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, si, nil, nil, dacl, nil))
	}
	files := 0
	for _, d := range []string{"", "a dir", "a dir/in it", "hidden dir", "own perms", "own perms/below", "z"} {
		dir := filepath.Join(src, filepath.FromSlash(d))
		must(os.MkdirAll(dir, 0o755))
		if d == "own perms" {
			setSDDL(dir, "D:PAI(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)")
		}
		for i := 0; i < len(attrs)*len(sddls); i++ {
			p := filepath.Join(dir, fmt.Sprintf("a file with a long name %d.txt", i))
			must(os.WriteFile(p, []byte{byte(i)}, 0o644))
			if s := sddls[i/len(attrs)]; s != "" {
				setSDDL(p, s)
			}
			files++
		}
	}
	// A file with names in folders before and after its own.
	first := filepath.Join(src, "a dir", "a file with a long name 0.txt")
	for _, n := range []string{"own perms/below/linked", "z/linked"} {
		must(os.Link(first, filepath.Join(src, filepath.FromSlash(n))))
	}
	// The attributes last: the permissions above change them.
	for _, d := range []string{"", "a dir", "a dir/in it", "hidden dir", "own perms", "own perms/below", "z"} {
		for i := 0; i < len(attrs)*len(sddls); i++ {
			winSetAttrs(t, filepath.Join(src, filepath.FromSlash(d), fmt.Sprintf("a file with a long name %d.txt", i)), attrs[i%len(attrs)])
		}
	}
	winSetAttrs(t, filepath.Join(src, "hidden dir"), hid|sys)
	winSetAttrs(t, filepath.Join(src, "a dir"), ro)
	// So that the temporary folder can be removed.
	defer func() {
		_ = filepath.WalkDir(filepath.Dir(src), func(p string, _ fs.DirEntry, err error) error {
			if w, e := windows.UTF16PtrFromString(p); e == nil {
				_ = windows.SetFileAttributes(w, normal)
			}
			return nil
		})
	}()

	c := NewNTFSMetaCollector(src, "h")
	must(filepath.Walk(src, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		// One folder's files have no recorded details.
		if filepath.Dir(p) == filepath.Join(src, "z") {
			return nil
		}
		return c.Collect(p, fi, fi.IsDir())
	}))
	meta, err := c.FinalizeRaw()
	must(err)
	var buf bytes.Buffer
	a := &PXARArchive{ArchiveName: "t.pxar.didx",
		WriteCB:        func(b []byte) error { buf.Write(b); return nil },
		CatalogWriteCB: func([]byte) error { return nil }}
	a.Create()
	_, err = a.WriteDir(src, "", true)
	must(err)

	attrsUnder := func(root string) map[string]uint32 {
		out := map[string]uint32{}
		must(filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
			if err == nil && p != root {
				rel, _ := filepath.Rel(root, p)
				out[rel] = winAttrsOf(t, p)
			}
			return err
		}))
		return out
	}
	const fat = hid | sys | arc
	want := attrsUnder(src)
	saved := applyFlagsOS
	defer func() { applyFlagsOS = saved }()
	calls := 0
	applyFlagsOS = func(p string, f uint64) error { calls++; return saved(p, f) }

	// restore returns the attributes of the files, the calls of the last pass
	// and those needed.
	restore := func(marks, parallel, again bool) (map[string]uint32, int) {
		t.Helper()
		dest := filepath.Join(t.TempDir(), "restored")
		rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
		for n := 0; ; n++ {
			r := NewPXARReader(buf.Bytes())
			r.SetRestoreDetails(EntryMetaOptions{Xattrs: true, Attributes: true})
			var list *ExtractedList
			var err error
			if parallel {
				list, err = r.ExtractListParallel(rw, nil, true, 3)
			} else {
				list, err = r.ExtractList(rw, nil, true)
			}
			must(err)
			var fl RestoredFiles = list
			if !marks {
				s, err := list.Slice()
				must(err)
				fl = FileSlice(s)
			}
			res, err := ApplyFileMetaOf(meta, fl, RestoreChoices{}.MetaApply())
			must(err)
			if res.Failed > 0 {
				t.Fatalf("%d failed: %v", res.Failed, res.Errors)
			}
			calls = 0
			_, err = ApplyEntryFlagsOf(fl)
			must(err)
			must(list.Close())
			if !again || n == 1 {
				return attrsUnder(dest), calls
			}
		}
	}
	for _, again := range []bool{false, true} {
		for _, parallel := range []bool{false, true} {
			full, fullCalls := restore(false, parallel, again)
			got, gotCalls := restore(true, parallel, again)
			label := fmt.Sprintf("restored over %v, parallel %v", again, parallel)
			t.Logf("%s: the last pass set the flags of %d files and folders, %d without marks (of %d files)", label, gotCalls, fullCalls, files)
			if len(got) != len(want) || len(full) != len(want) {
				t.Errorf("%s: %d and %d files and folders, want %d", label, len(got), len(full), len(want))
			}
			for p, w := range want {
				if got[p] != full[p] {
					t.Errorf("%s: %s has attributes %#x, %#x with the full pass (source %#x)", label, p, got[p], full[p], w)
				}
				// What has no flag recorded and no details keeps what Windows
				// gave it, as before.
				if w&fat != 0 && got[p]&fat != w&fat {
					t.Errorf("%s: %s has attributes %#x, source %#x", label, p, got[p], w)
				}
			}
			if !again && gotCalls > fullCalls/3 {
				t.Errorf("%s: the last pass still set the flags of %d of %d", label, gotCalls, fullCalls)
			}
		}
	}
}
