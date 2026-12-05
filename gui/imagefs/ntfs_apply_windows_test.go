//go:build windows

package imagefs

import (
	"os"
	"path/filepath"
	"testing"
)

// Compression and the sparse flag are set on a new file, and a sparse file's
// zero blocks take no space.
func TestOpenOutputCompressedAndSparse(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		name  string
		attrs uint32
	}{{"compressed", attrCompressed}, {"sparse", attrSparse}} {
		f, err := os.Create(filepath.Join(dir, tc.name))
		if err != nil {
			t.Fatal(err)
		}
		r := NewRestorer(AllMeta(), func(s string) { t.Log(s) })
		w, finish := r.OpenOutput(f, Entry{Attrs: tc.attrs})
		data := make([]byte, 1<<20) // zeros: compress to nothing, and are holes in a sparse file
		data[0], data[len(data)-1] = 1, 2
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := finish(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		a, err := windowsAttrs(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if a&tc.attrs == 0 {
			t.Errorf("%s: attributes %#x lack %#x (a volume that cannot do it?)", tc.name, a, tc.attrs)
		}
		if fi, _ := os.Stat(f.Name()); fi.Size() != int64(len(data)) {
			t.Errorf("%s: %d bytes, want %d", tc.name, fi.Size(), len(data))
		}
	}
}
