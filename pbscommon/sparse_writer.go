package pbscommon

import (
	"bytes"
	"io"
	"os"
	"runtime"
)

// sparseBlock is the size of the pieces checked for zeros. A piece that is all
// zeros is skipped with a seek, so the file system leaves a hole there and the
// restored file takes no more disk space than the original sparse file did.
// The official client restores sparse files the same way.
const sparseBlock = 4096

// sparseFile writes a restored file's content, leaving holes where the
// content is zeros. It is only used on a fresh temporary file, which starts
// empty at offset 0.
type sparseFile struct {
	f   *os.File
	pos int64 // where the next byte goes
	end int64 // how far real writes reached
}

// sparseOutput returns the writer for a restored file's content and a finish
// function to call before closing it. On Windows the file is written in full:
// NTFS only leaves holes in a file marked sparse, and a seek past the end
// would just write the zeros itself.
func sparseOutput(f *os.File) (io.Writer, func() error) {
	return sparseOutputFor(f, false)
}

// sparseOutputFor is sparseOutput with, on Windows, a file already marked
// sparse (FSCTL_SET_SPARSE): there the zeros are skipped too, and NTFS leaves
// the holes. A Windows file that is not marked is still written in full.
func sparseOutputFor(f *os.File, markedSparse bool) (io.Writer, func() error) {
	if runtime.GOOS == "windows" && !markedSparse {
		return f, func() error { return nil }
	}
	s := &sparseFile{f: f}
	return s, s.finish
}

func (s *sparseFile) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		k := len(p)
		if k > sparseBlock {
			k = sparseBlock
		}
		piece := p[:k]
		if allZero(piece) {
			if _, err := s.f.Seek(int64(k), io.SeekCurrent); err != nil {
				return n, err
			}
		} else {
			if _, err := s.f.Write(piece); err != nil {
				return n, err
			}
			s.end = s.pos + int64(k)
		}
		s.pos += int64(k)
		n += k
		p = p[k:]
	}
	return n, nil
}

// finish sets the file's length when it ends in a hole, which a seek alone
// does not do.
func (s *sparseFile) finish() error {
	if s.pos > s.end {
		return s.f.Truncate(s.pos)
	}
	return nil
}

var zeroBlock [sparseBlock]byte

func allZero(b []byte) bool {
	return bytes.Equal(b, zeroBlock[:len(b)])
}
