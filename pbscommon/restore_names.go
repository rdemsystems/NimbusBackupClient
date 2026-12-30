package pbscommon

import (
	"errors"
	"hash/maphash"
	"os"
	"path/filepath"
	"sync"
)

// restoreNames keeps the files of one restore out of each other's way: names
// that differ only in case (restore_case.go), names that are another file's
// short name (restore_shortname_windows.go) and raw exports of encrypted files
// (placeNamedEFS).
type restoreNames struct {
	// caseNames are the files and links this restore is making: the hash of
	// the place on disk (casePlace) to the hash of the path (caseSeed). Two
	// paths with one place are a clash (see caseClash). One bit says that the
	// file was there and is kept (caseKept). caseDirs are the folders last
	// asked about. Touched only by the walk.
	caseNames map[uint64]uint64
	caseDirs  map[string]caseDir
	caseSeed  maphash.Seed
	// clashesNamed counts the clashes whose other name was looked for on disk
	// (caseClash). foldersSeen says of the folders last asked about why nothing
	// may go into them (throughOtherLink). Touched only by the walk.
	clashesNamed int
	foldersSeen  map[string]string
	// placing is held by a worker that puts a file under a name that may be
	// another file's short name (putInPlace, Windows).
	placing sync.RWMutex
	// efsNames are the files called <name>.efs this restore has written; true
	// for the raw export of an encrypted file that could not be made again.
	efsMu    sync.Mutex
	efsNames map[string]bool
	// written are the paths a walk made before it failed and the extraction
	// started again (noteWritten), nil otherwise.
	written     map[uint64]struct{}
	writtenSeed maphash.Seed
	// linkGuard, when set, is asked about each symbolic link or junction met
	// in the place of a folder the restore writes into (throughOtherLink):
	// "" lets it be followed, otherwise the reason nothing goes through it.
	linkGuard func(dir string) string
	// placeGuard, when set, is asked about the place of each file, folder
	// and link before it is made there (placeRefused): "" lets it be made,
	// otherwise the reason it is left out.
	placeGuard func(fullPath string) string
	// win gives the entries of an extraction on Windows names Windows takes
	// (winnames.go). Kept when a walk starts again, so every entry keeps the
	// name it was given. Touched only by the walk.
	win winNames
}

// SetLinkGuard makes the restore ask guard about each symbolic link or
// junction met in the place of a folder below its destination, before
// anything is looked at or written through it (throughOtherLink): "" lets it
// be followed, otherwise the entries below it are left out with that reason.
// Call before restoring.
func (r *RestoreNames) SetLinkGuard(guard func(dir string) string) { r.n.linkGuard = guard }

// SetPlaceGuard makes the restore ask guard about the place of each file,
// folder and link before it is made there, after the link guard has had its
// word on the folders on the way: "" lets it be made, otherwise it is left
// out with that reason. Call before restoring.
func (r *RestoreNames) SetPlaceGuard(guard func(fullPath string) string) { r.n.placeGuard = guard }

// noteWritten remembers what is in extracted, before the walk starts again from
// the beginning: it is not "already there" then.
func (pr *restoreNames) noteWritten(extracted *ExtractedList) {
	pr.written, pr.writtenSeed = make(map[uint64]struct{}), maphash.MakeSeed()
	_ = extracted.Each(func(_ int, f *PXARExtractedFile) bool {
		if !f.Skipped && !f.Existed {
			pr.written[maphash.String(pr.writtenSeed, f.Path)] = struct{}{}
		}
		return true
	})
}

func (pr *restoreNames) wroteBefore(fullPath string) bool {
	if pr.written == nil {
		return false
	}
	_, ok := pr.written[maphash.String(pr.writtenSeed, fullPath)]
	return ok
}

// RestoreNames does the same for a restore from a disk image, which writes one
// file at a time. The zero value is ready; use one for each restore.
type RestoreNames struct {
	n     restoreNames
	again bool // the name claimed last was claimed before
}

// Folder says why the folder archivePath cannot be restored as dest ("" when it
// can). Call it before making the folder.
func (r *RestoreNames) Folder(archivePath, dest string) string {
	if why := r.n.placeRefused(archivePath, dest, true); why != "" {
		return why
	}
	return r.n.shortNameInWay(archivePath, dest)
}

// Claim makes the folder that the file or link archivePath goes into and takes
// dest for it, or says why it cannot be made there. expected: there is
// something already, which is kept.
func (r *RestoreNames) Claim(archivePath, dest string, overwrite bool) (why string, expected bool) {
	if why := r.n.placeRefused(archivePath, dest, false); why != "" {
		return why, false
	}
	if why := r.n.shortNameInWay(archivePath, dest); why != "" {
		return why, false
	}
	if err := os.MkdirAll(OSPath(filepath.Dir(dest)), 0o755); err != nil {
		return err.Error(), false
	}
	// Asked again once the folders are there, before the file is made in
	// them: one on the way may have been swapped for a link meanwhile.
	if why := r.n.placeAgain(dest); why != "" {
		return why, false
	}
	if why, expected := r.n.inTheWay(archivePath, dest, overwrite); why != "" {
		return why, expected
	}
	r.again = false
	if caseFolds && r.n.caseNames != nil {
		_, r.again = r.n.caseNames[r.n.casePlace(dest)]
	}
	r.n.noteCaseName(dest)
	return "", false
}

// Drop gives up the name claimed last, whose file or link was not made. One that
// an earlier entry of the same path has stays taken.
func (r *RestoreNames) Drop(dest string) {
	if caseFolds && r.n.caseNames != nil && !r.again {
		delete(r.n.caseNames, r.n.casePlace(dest))
	}
}

// Place gives the written temporary file tmp the name dest, which was claimed.
// The place guard (SetPlaceGuard) is asked again right before, as a folder on
// the way may have been swapped for a link since the name was claimed.
func (r *RestoreNames) Place(tmp, dest string) error {
	if why := r.n.placeAgain(dest); why != "" {
		return errors.New(why)
	}
	return r.n.putInPlace(tmp, OSPath(dest), dest, true)
}
