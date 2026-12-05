package pbscommon

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// The content written through sparseOutput must read back exactly, whatever
// mix of zeros and data it has, including a file that ends in zeros and one
// that is only zeros.
func TestSparseOutputContent(t *testing.T) {
	data := make([]byte, 3*sparseBlock+100)
	copy(data[10:], "start")
	copy(data[2*sparseBlock+5:], "middle")
	cases := map[string][]byte{
		"empty":          {},
		"zeros only":     make([]byte, 5*sparseBlock+7),
		"data then hole": append([]byte("abc"), make([]byte, 4*sparseBlock)...),
		"mixed":          data,
		"no zeros":       bytes.Repeat([]byte{1}, 2*sparseBlock+3),
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "sparse")
			if err != nil {
				t.Fatal(err)
			}
			dst, finish := sparseOutput(f)
			// Odd sized writes, as io.Copy may give.
			src := bytes.NewReader(want)
			if _, err := io.CopyBuffer(dst, struct{ io.Reader }{src}, make([]byte, 1000)); err != nil {
				t.Fatal(err)
			}
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("content differs: got %d bytes, want %d", len(got), len(want))
			}
		})
	}
}

// A large all zeros file restored through sparseOutput should take far less
// disk space than its length where the file system supports holes.
func TestSparseOutputLeavesHoles(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	dst, finish := sparseOutput(f)
	const size = 64 << 20
	if _, err := io.CopyN(dst, zeroReader{}, size); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() != size {
		t.Fatalf("size %d, want %d", st.Size(), size)
	}
	if used, ok := diskUsage(st); ok && used > size/2 {
		if runtime.GOOS == "linux" {
			t.Errorf("the file takes %d of %d bytes on disk; the zeros were written, not left as a hole", used, size)
		} else {
			t.Logf("file system kept %d of %d bytes on disk (no hole support here?)", used, size)
		}
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}
