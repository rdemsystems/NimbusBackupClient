package pbscommon

import (
	"os"
	"path/filepath"
	"testing"
)

// A top folder the restore creates carries ArchiveTopPath, so that its
// recorded metadata is found; one that was there before is not listed.
func TestTopFolderArchivePath(t *testing.T) {
	for _, parallel := range []bool{false, true} {
		for _, existed := range []bool{false, true} {
			top := filepath.Join(t.TempDir(), "top")
			if existed {
				if err := os.Mkdir(top, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			rewriter := func(p string) string { return filepath.Join(top, filepath.FromSlash(p)) }
			pr := NewPXARReader(standardPXAR(t))
			var files []PXARExtractedFile
			var err error
			if parallel {
				files, err = pr.ExtractWithRewriterParallel(rewriter, nil, false, 4)
			} else {
				files, err = pr.ExtractWithRewriter(rewriter, nil, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, f := range files {
				if f.ArchivePath == ArchiveTopPath {
					n++
					if f.Path != top || !f.IsDir {
						t.Errorf("parallel=%v: top folder is %+v, want %s", parallel, f, top)
					}
				}
			}
			want := 1
			if existed {
				want = 0
			}
			if n != want {
				t.Errorf("parallel=%v existed=%v: %d top folders listed, want %d", parallel, existed, n, want)
			}
		}
	}
}
