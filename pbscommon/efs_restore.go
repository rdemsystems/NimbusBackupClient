package pbscommon

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Restoring what the metadata record says about how a file was stored:
// sparse files (marked sparse before they are written, so zero runs become
// holes), and files encrypted with EFS (stored as a raw export, recreated
// encrypted on a Windows NTFS restore and saved as "<name>.efs" anywhere else).

// SetFileMetaInfo gives a restore each file's recorded details by archive
// path, from the backup's metadata record (FileMetaInfoFor). Without it every
// file is written as plain content. Call before Extract*.
func (pr *PXARReader) SetFileMetaInfo(fn func(archivePath string) *FileMetaEntry) { pr.fileInfo = fn }

// FileMetaInfoFor returns the lookup SetFileMetaInfo takes from one archive's
// metadata record: the entries of files that are EFS raw exports or were
// sparse (nil when there are none: older backups, other systems).
func FileMetaInfoFor(meta *BackupFileMeta) func(string) *FileMetaEntry {
	if meta == nil {
		return nil
	}
	m := map[string]*FileMetaEntry{}
	_ = meta.EachEntry(func(e *FileMetaEntry) bool {
		if !e.IsDir && e.Link == nil && (e.EFS || e.Attrs&attrSparse != 0) {
			m[e.Path] = e
		}
		return true
	})
	if len(m) == 0 {
		return nil
	}
	return func(p string) *FileMetaEntry { return m[p] }
}

// SetDirInit gives a restore a call to make for each folder right after it is
// made, before anything is created in it: the case-sensitive flag of a
// Windows folder (DirInitFor) can be changed only on an empty folder. The call
// returns a note when it could not do what the backup recorded. Call before
// Extract*.
func (pr *PXARReader) SetDirInit(fn func(archivePath, osPath string) string) { pr.dirInit = fn }

// initDir runs SetDirInit's function for the folder just made at fullPath,
// unless it is, under a name in another case, one this restore has already made
// (Dir and dir in a destination that does not keep them apart). Changing the
// case-sensitive flag of that one would change which names are the same among
// the files already in it.
func (pr *PXARReader) initDir(archivePath, fullPath string) string {
	if pr.dirInit == nil {
		return ""
	}
	if _, clash := pr.clashes(fullPath); clash {
		return "another folder of this restore, whose name differs only in case, is the same folder here: it keeps the case-sensitive setting of that one"
	}
	pr.noteCaseName(fullPath)
	return pr.dirInit(archivePath, OSPath(fullPath))
}

func (pr *PXARReader) recordedFile(archivePath string) *FileMetaEntry {
	if pr.fileInfo == nil {
		return nil
	}
	return pr.fileInfo(archivePath)
}

// contentOut is the writer for a new restored file's content and the call to
// make once it is written. A file recorded as sparse is marked sparse first
// (Windows, NTFS), so the holes in it stay holes.
func (pr *PXARReader) contentOut(out *os.File, e PXARTreeEntry, payload *io.SectionReader) (w io.Writer, finish func() error, rawEFS bool) {
	marked := false
	fm := pr.recordedFile(e.Path)
	if runtime.GOOS == "windows" {
		if fm != nil && !fm.EFS && fm.Attrs&attrSparse != 0 && fm.Attrs&attrCompressed == 0 {
			marked = markSparse(out)
		}
	}
	rawEFS = fm != nil && fm.EFS
	if !rawEFS && e.Size >= efsMinExport && payload != nil {
		rawEFS = hasEFSExportHeader(payload)
	}
	w, finish = sparseOutputFor(out, marked)
	return w, finish, rawEFS
}

// A raw EFS export begins with a fixed header (the UTF-16 text "ROBS" after a
// 4 byte tag) and is never shorter than a few hundred bytes. A restore that
// has lost the metadata record (it could not be downloaded) still recognises
// an export by it, so it is never written out under the file's own name as if
// it were the plain content.
const efsMinExport = 512

var efsExportHeader = []byte{0x00, 0x01, 0x00, 0x00, 'R', 0, 'O', 0, 'B', 0, 'S', 0}

// hasEFSExportHeader reports whether a file's content starts with it. It
// reads from the archive, ahead of the copy, so no second file is opened.
func hasEFSExportHeader(payload io.ReaderAt) bool {
	var b [12]byte
	if n, _ := payload.ReadAt(b[:], 0); n < len(b) {
		return false
	}
	return string(b[:]) == string(efsExportHeader)
}

// placed is where a restored file ended up.
type placed struct {
	path string // the path to report (fullPath, or "<fullPath>.efs")
	osp  string // path as the OS must be given it
	efs  string // EFSRestored, EFSSaved or ""
	note string
}

// placeFile puts the written temporary file in its place. An ordinary file
// replaces what is there. A raw EFS export is recreated as the encrypted file
// (Windows, NTFS) or, when that is not possible, kept as "<name>.efs": it is
// never written under the file's own name, as if it were the plain content.
func (pr *PXARReader) placeFile(rawEFS bool, tmpPath, osp, fullPath string) (placed, error) {
	if !rawEFS {
		if strings.EqualFold(filepath.Ext(fullPath), ".efs") {
			return placed{path: fullPath, osp: osp}, pr.placeNamedEFS(tmpPath, osp, fullPath, false)
		}
		return placed{path: fullPath, osp: osp}, pr.putInPlace(tmpPath, osp, fullPath, true)
	}
	saveRaw := func(why string) (placed, error) {
		dst := osp + ".efs"
		if err := pr.placeNamedEFS(tmpPath, dst, fullPath+".efs", true); err != nil {
			return placed{}, err
		}
		return placed{path: fullPath + ".efs", osp: dst, efs: EFSSaved, note: why}, nil
	}
	if runtime.GOOS != "windows" {
		return saveRaw("an encrypted (EFS) file can only be recreated by a restore on Windows, onto an NTFS drive")
	}
	staged := tmpPath + ".efs"
	if err := importEFSFile(tmpPath, staged); err != nil {
		_ = os.Remove(staged)
		return saveRaw(err.Error())
	}
	_ = os.Remove(tmpPath)
	if err := pr.putInPlace(staged, osp, fullPath, true); err != nil {
		_ = os.Remove(staged)
		return placed{}, err
	}
	return placed{path: fullPath, osp: osp, efs: EFSRestored, note: efsCertWarning(osp)}, nil
}

// placeNamedEFS is putInPlace for a file called <name>.efs: one of the archive,
// or (raw) the export of <name>, a place the walk knows nothing of. The two
// never replace each other, and an export replaces what was there before only
// when the restore may overwrite.
func (pr *PXARReader) placeNamedEFS(tmp, osp, fullPath string, raw bool) error {
	pr.efsMu.Lock()
	defer pr.efsMu.Unlock()
	k := efsNameKey(fullPath)
	if was, ok := pr.efsNames[k]; ok && was != raw {
		return errors.New(efsNameClash(fullPath))
	}
	if raw && (!pr.replaceThere || pr.keepFiles) && !pr.wroteBefore(fullPath) {
		if _, err := os.Lstat(osp); err == nil {
			return fmt.Errorf("%s already exists", fullPath)
		}
	}
	if err := pr.putInPlace(tmp, osp, fullPath, !raw); err != nil {
		return err
	}
	pr.noteEFSName(k, raw)
	return nil
}

func (pr *restoreNames) noteEFSName(k string, raw bool) {
	if pr.efsNames == nil {
		pr.efsNames = map[string]bool{}
	}
	pr.efsNames[k] = raw
}

// claimEFSName takes fullPath for a link or special file, so that no raw export
// is put there later; false when one has it.
func (pr *restoreNames) claimEFSName(fullPath string) bool {
	if !strings.EqualFold(filepath.Ext(fullPath), ".efs") {
		return true
	}
	pr.efsMu.Lock()
	defer pr.efsMu.Unlock()
	k := efsNameKey(fullPath)
	if pr.efsNames[k] {
		return false
	}
	pr.noteEFSName(k, false)
	return true
}

// efsNameTaken reports whether fullPath is now the raw export of another file.
func (pr *restoreNames) efsNameTaken(fullPath string) bool {
	if !strings.EqualFold(filepath.Ext(fullPath), ".efs") {
		return false
	}
	pr.efsMu.Lock()
	defer pr.efsMu.Unlock()
	return pr.efsNames[efsNameKey(fullPath)]
}

func efsNameKey(fullPath string) string {
	if caseFolds {
		return foldName(fullPath)
	}
	return fullPath
}

func efsNameClash(fullPath string) string {
	return fmt.Sprintf("%s is also the name this restore gives the encrypted (EFS) file %s, which cannot be recreated here: restore one of them to another folder", filepath.Base(fullPath), strings.TrimSuffix(filepath.Base(fullPath), filepath.Ext(fullPath)))
}

// EFSBackupWarning is the line a backup that archived n encrypted (EFS) files
// in their encrypted form adds to its log and result ("" for none).
func EFSBackupWarning(n int) string {
	if n <= 0 {
		return ""
	}
	noun := "encrypted (EFS) files were"
	if n == 1 {
		noun = "encrypted (EFS) file was"
	}
	return fmt.Sprintf("%d %s backed up in their encrypted form; they open only with the EFS certificate of the user who encrypted them. Export that certificate (Manage file encryption certificates) if you might restore onto a reinstalled Windows", n, noun)
}

// BackupPrivilegeNote is the line a backup adds to its log, once, when it
// runs with the Windows backup privilege on.
const BackupPrivilegeNote = "Backup privilege on: files this account has no permission to read are read with backup rights, with their permissions, attributes, streams and extended attributes"

// EFSSummary is what a restore did with encrypted (EFS) files, for the
// result lines.
type EFSSummary struct {
	Restored int // recreated encrypted
	Saved    int // written as <name>.efs
	NoCert   int // restored, but the restoring account lacks the certificate
	Plain    int // encrypted when an older version backed them up as plain content
	Lines    []string
}

// plainEncrypted reports whether e is a file with the encrypted attribute
// that an older version backed up as its plain content (no EFS mark).
func plainEncrypted(e *FileMetaEntry) bool {
	return !e.IsDir && e.Link == nil && !e.EFS && e.Attrs&attrEncrypted != 0
}

// SummarizeEFS reads what a restore did with encrypted files from its
// results (files) and the backup's metadata record (meta, may be nil).
func SummarizeEFS(files []PXARExtractedFile, meta *BackupFileMeta) EFSSummary {
	s, _ := SummarizeEFSOf(FileSlice(files), meta)
	return s
}

// SummarizeEFSOf is SummarizeEFS for any list of results; the error is one
// reading the list or the details back from disk.
func SummarizeEFSOf(files RestoredFiles, meta *BackupFileMeta) (EFSSummary, error) {
	var s EFSSummary
	const maxNamed = 10
	var notes, saved []string
	// Files an older version backed up as plain content, by path: only these
	// are looked for among the written files (a set of every written file was
	// large with millions of them).
	plain := map[string]bool{}
	if err := meta.EachEntry(func(e *FileMetaEntry) bool {
		if plainEncrypted(e) {
			plain[e.Path] = true
		}
		return true
	}); err != nil {
		return s, err
	}
	written := map[string]bool{}
	err := files.Each(func(_ int, f *PXARExtractedFile) bool {
		switch f.EFS() {
		case EFSRestored:
			s.Restored++
			if f.EFSNote() != "" {
				s.NoCert++
				if len(notes) < maxNamed {
					notes = append(notes, f.Path+": "+f.EFSNote())
				}
			}
		case EFSSaved:
			s.Saved++
			if len(saved) < maxNamed {
				saved = append(saved, f.Path+": "+f.EFSNote())
			}
		}
		if !f.Skipped && !f.IsDir && f.ArchivePath != "" && plain[f.ArchivePath] {
			written[f.ArchivePath] = true
		}
		return true
	})
	if err != nil {
		return s, err
	}
	if len(written) > 0 {
		if err := meta.EachEntry(func(e *FileMetaEntry) bool {
			if plainEncrypted(e) && written[e.Path] {
				s.Plain++
			}
			return true
		}); err != nil {
			return s, err
		}
	}
	if s.Restored > 0 {
		s.Lines = append(s.Lines, fmt.Sprintf("%d encrypted (EFS) files restored in their encrypted form: they open only for the user who encrypted them, with that user's EFS certificate", s.Restored))
	}
	for _, n := range notes {
		s.Lines = append(s.Lines, "Warning: "+n)
	}
	if s.Saved > 0 {
		s.Lines = append(s.Lines, fmt.Sprintf("%d encrypted (EFS) files could not be recreated here and were saved as <name>.efs, which only a restore on Windows onto an NTFS drive can turn back into the encrypted file (for example %s)", s.Saved, saved[0]))
	}
	if s.Plain > 0 {
		s.Lines = append(s.Lines, fmt.Sprintf("%d files were encrypted (EFS) when an older version backed them up, and it stored their content as plain data, so they are restored as plain files: encrypt them again if you want them encrypted (cipher /e, or Properties, Advanced, Encrypt contents)", s.Plain))
	}
	return s, nil
}
