package pbscommon

import (
	"fmt"
	"io"
	"os"
)

// efsNoter is a metadata collector that wants to know which files are archived
// as raw EFS exports (NTFSMetaCollector).
type efsNoter interface{ NoteEFS(path string) }

// writeEFSFile archives a file encrypted with NTFS EFS in its encrypted form:
// its raw export (OpenEncryptedFileRaw / ReadEncryptedFileRaw) is the file's
// content in the archive, and the metadata record marks the entry as an EFS
// export so a restore knows. The file is never read through the normal file
// API, which would decrypt it for its owner, and when the export cannot be made
// the file is left out as a read error: an encrypted file is never archived
// decrypted.
//
// The export is held in a temporary file first, because the archive's payload
// header carries the size, which is not the file's size.
func (a *PXARArchive) writeEFSFile(path, basename string, fileInfo os.FileInfo, meta *EntryMeta) (CatalogFile, error) {
	spool, err := exportEFSSpool(OSPath(path))
	if a.walkMustStop(err) {
		return CatalogFile{}, err
	}
	if err != nil {
		a.addReadError(fmt.Sprintf("Cannot read encrypted (EFS) file: %s (Error: %v); it is left out, never saved decrypted", path, err))
		return CatalogFile{}, nil
	}
	defer spool.Close()

	if a.MetaCollector != nil {
		if n, ok := a.MetaCollector.(efsNoter); ok {
			n.NoteEFS(path)
		}
		if err := a.MetaCollector.Collect(path, fileInfo, false); err != nil {
			a.SkippedFiles = append(a.SkippedFiles,
				fmt.Sprintf("Metadata collect failed for file %s: %v", path, err))
		}
	}
	a.EFSFiles++

	a.writeFileHead(basename, fileInfo, meta)
	size := uint64(spool.Size)
	out, flush, err := a.beginPayload(size, true)
	if err != nil {
		return CatalogFile{}, err
	}
	buf := make([]byte, 64*1024)
	var written uint64
	for written < size {
		if err := a.Pause.Wait(a.Ctx); err != nil {
			return CatalogFile{}, err
		}
		n, rerr := spool.Read(buf)
		if n > 0 {
			out.Write(buf[:n])
			written += uint64(n)
			if a.OnData != nil {
				a.OnData(n)
			}
			if ferr := flush(); ferr != nil {
				return CatalogFile{}, ferr
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return CatalogFile{}, fmt.Errorf("reading the export of %s: %w", path, rerr)
		}
	}
	if written != size {
		return CatalogFile{}, fmt.Errorf("the export of %s ended after %d of %d bytes", path, written, size)
	}
	if err := a.Flush(); err != nil {
		return CatalogFile{}, err
	}
	return CatalogFile{Name: basename, MTime: a.catalogMTime(fileInfo), Size: size}, nil
}
