package pbscommon

import (
	"bufio"
	"io"
	"os"
)

// Temporary files a large restore keeps its lists in (extracted_list.go,
// filemeta_disk.go) instead of memory: a restore of millions of files needed
// gigabytes for them (issue #180). A large backup keeps its details there
// too, and the previous snapshot's files (payload_reuse_files.go).
//
// The file is gone as soon as nothing has it open, whatever ends the
// restore: on Unix it is removed right after it is made, and on Windows it is
// made to be deleted when closed (FILE_FLAG_DELETE_ON_CLOSE), which the system
// does for a process that stops or crashes as well. So a stopped restore
// leaves nothing that a new one could trip over, and each file has its own
// random name.

// RestoreSpillDir is the folder those files are made in; "" is the system's
// temporary folder (os.TempDir).
var RestoreSpillDir = ""

// spillFile is one such file: written in order through a buffer, then read
// back (ReadAt) once the buffer is flushed. Writes go to their own offset
// (WriteAt), never through the file's position, so reads in between cannot
// move them.
type spillFile struct {
	f    *os.File
	w    *bufio.Writer
	size int64 // bytes written, flushed or not
}

func newSpillFile() (*spillFile, error) {
	f, err := createSpillFile(RestoreSpillDir)
	if err != nil {
		return nil, err
	}
	return &spillFile{f: f, w: bufio.NewWriterSize(io.NewOffsetWriter(f, 0), 1<<20)}, nil
}

// write appends p and returns where it starts.
func (s *spillFile) write(p []byte) (int64, error) {
	off := s.size
	n, err := s.w.Write(p)
	s.size += int64(n)
	return off, err
}

// flush makes everything written readable through readerAt.
func (s *spillFile) flush() error { return s.w.Flush() }

// section is the part of the file written so far, once flushed.
func (s *spillFile) section() *io.SectionReader { return io.NewSectionReader(s.f, 0, s.size) }

// truncate empties the file for a new start.
func (s *spillFile) truncate() error {
	s.w.Reset(io.NewOffsetWriter(s.f, 0))
	s.size = 0
	return s.f.Truncate(0)
}

func (s *spillFile) close() error {
	if s == nil || s.f == nil {
		return nil
	}
	err := s.f.Close()
	s.f = nil
	return err
}
