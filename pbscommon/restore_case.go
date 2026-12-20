package pbscommon

import (
	"fmt"
	"hash/maphash"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Two names that differ only in case (a.txt and A.txt) can both exist in a
// case-sensitive folder (a Linux backup, or a Windows folder with the
// case-sensitive flag), but not in an ordinary Windows folder or on an ordinary
// Mac disk, where two ways of storing an accent are one too: the second file
// would silently take the place of the first, or be taken for it. A restore
// that meets such a pair reports the second as failed, with the reason, instead
// of leaving it out as "already there and kept".
//
// Whether two paths are one place is decided by the folder they end in, as the
// system names it, and the file's name in that folder, not by comparing the
// paths: Dir\a.txt and dir\a.txt are one file when Dir and dir are one folder
// and two when they are not.

// caseFolds reports whether this system may treat names that differ only in
// case as one (an ordinary NTFS folder does, and an ordinary APFS volume).
const caseFolds = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// caseDir is a folder files are restored into: the one path (Windows) or number
// (macOS) the system gives it however it was reached, whether it keeps names
// that differ only in case apart, and by which rule it takes two as one (a text
// that is the same for both).
type caseDir struct {
	id        string
	sensitive bool
	fold      func(string) string
}

// caseDirsKept bounds the folders remembered (restoreNames.caseDirs): the walk
// goes through the files of one folder, and of those above it, together.
const caseDirsKept = 1024

func (pr *restoreNames) caseDirOf(dir string) caseDir {
	if d, ok := pr.caseDirs[dir]; ok {
		return d
	}
	id, sensitive, fold := folderOnDisk(OSPath(dir))
	if id == "" {
		// It cannot be asked: paths that differ only in case count as one, by the
		// widest rule of any disk here. Not remembered, as it may only not be
		// there yet.
		return caseDir{foldName(dir), sensitive, widestFold}
	}
	if pr.caseDirs == nil || len(pr.caseDirs) >= caseDirsKept {
		pr.caseDirs = make(map[string]caseDir)
	}
	d := caseDir{id, sensitive, fold}
	pr.caseDirs[dir] = d
	return d
}

// casePlace is the place on disk fullPath names, as a hash: the same for every
// path that leads to the same file. Its folder must be there.
func (pr *restoreNames) casePlace(fullPath string) uint64 {
	return maphash.String(pr.caseSeed, pr.placeOf(fullPath))
}

func (pr *restoreNames) placeOf(fullPath string) string {
	d, name := pr.caseDirOf(filepath.Dir(fullPath)), filepath.Base(fullPath)
	if d.sensitive {
		name = storedForm(name)
	} else {
		name = d.fold(name)
	}
	return d.id + "\x00" + name
}

// caseClash says why the file or link about to be made at fullPath cannot be,
// when another one this restore made (noteCaseName) has its place on disk under
// a path that differs in case: "" when there is none. Called from the walk,
// never from a worker, once the file's folder is there.
func (pr *restoreNames) caseClash(fullPath string) string {
	written, clash := pr.clashes(fullPath)
	if !clash {
		return ""
	}
	folder, name := filepath.Dir(fullPath), filepath.Base(fullPath)
	// Only the hash of the other path is kept (a map of millions of paths took
	// about 200 MB for a million files), so its name is looked for on disk. A
	// worker of a parallel extraction may still be writing it.
	there, spelled := "", folder
	if runtime.GOOS != "darwin" || pr.clashesNamed < clashesNamedMax {
		pr.clashesNamed++
		there, spelled = nameOnDisk(OSPath(fullPath)), spelledFolder(folder, pr.caseDirOf(folder).id)
	}
	if spelled != folder {
		for _, n := range []string{name, there} {
			dir, first := folder, spelled
			if n == "" || pr.pathHash(filepath.Join(first, n)) != written {
				continue
			}
			// The innermost folder the two spell differently.
			for {
				i, j := strings.LastIndexAny(dir, pathSeps), strings.LastIndexAny(first, pathSeps)
				if i < 0 || j < 0 {
					break
				}
				if dir[i+1:] != first[j+1:] {
					return caseClashNote(dir[:i+1], dir[i+1:], first[j+1:])
				}
				dir, first = dir[:i], first[:j]
			}
		}
	}
	sensitive := pr.caseDirOf(folder).sensitive // so it is not the case of the name
	switch {
	case sensitive && runtime.GOOS == "darwin" && (there == "" || there == name):
		return fmt.Sprintf("%s has the name of another file of this restore, with its accents stored in another way, and they are one name here: restore one of them to another folder", fullPath)
	case sensitive && there == "" || there == name:
		return fmt.Sprintf("%s differs only in case from another file of this restore and the folders they go into are one here: restore one of them to another folder", fullPath)
	case there == "":
		return fmt.Sprintf("%s differs only in case from another file of this restore and this folder is not case-sensitive: restore one of them to another folder%s", fullPath, caseElse(folder))
	}
	return caseClashNote(folder, name, there)
}

// clashesNamedMax bounds the clashes told with the other name: macOS finds it by
// reading the folder, which for each of many files in a large one takes hours.
const clashesNamedMax = 100

// clashes reports whether another file or link this restore made has the place
// of fullPath on disk, and the hash of its path.
func (pr *restoreNames) clashes(fullPath string) (written uint64, clash bool) {
	if !caseFolds || pr.caseNames == nil {
		return 0, false
	}
	written, ok := pr.caseNames[pr.casePlace(fullPath)]
	written &^= caseKept
	return written, ok && written != pr.pathHash(fullPath)
}

// placeRefused says why the entry archivePath must not be made at fullPath,
// whatever is there: "" when it may. folder: the entry is a folder. The names
// on the way are looked at first (namesRefused), then the place guard
// (SetPlaceGuard) is asked. Called from the walk, never from a worker.
func (pr *restoreNames) placeRefused(archivePath, fullPath string, folder bool) string {
	if why := pr.namesRefused(archivePath, fullPath, folder); why != "" {
		return why
	}
	if pr.placeGuard != nil {
		return pr.placeGuard(fullPath)
	}
	return ""
}

// placeAgain asks the place guard once more about fullPath, right before a
// file is created there and before it is moved into place, so a folder on
// the way swapped for a link after the entry was first looked at is seen
// with one entry's delay, not the run's. "" when there is no guard or it
// lets the file be made. The guard keeps nothing between calls and may be
// asked from a worker.
func (pr *restoreNames) placeAgain(fullPath string) string {
	if pr.placeGuard == nil {
		return ""
	}
	return pr.placeGuard(fullPath)
}

// LinkTargetRefused says why the symbolic link or junction at linkPath,
// leading to target, is not made: the place guard (SetPlaceGuard; may be
// nil) refuses the place it leads to, as it would refuse a file put there.
// So no link a restore makes leads a later write, or the passes after the
// extraction, into a place the guard keeps out (the service's own folders
// from the web page). A relative target is taken from the link's folder. ""
// when there is no guard or it lets the link be made.
func LinkTargetRefused(guard func(fullPath string) string, linkPath, target string) string {
	if guard == nil || target == "" {
		return ""
	}
	if why := guard(linkTargetPath(linkPath, target)); why != "" {
		return fmt.Sprintf("the link to %s is not made, as it leads to a place that is not written to: %s", target, why)
	}
	return ""
}

// namesRefused is placeRefused for the names: a colon or backslash Windows
// would take as something else, a link in the place of a folder.
func (pr *restoreNames) namesRefused(archivePath, fullPath string, folder bool) string {
	if !caseFolds {
		return ""
	}
	if archivePath == "" {
		// The archive's own place: a link there is the guard's to allow.
		return pr.rootThroughLink(fullPath, true)
	}
	names := strings.Split(archivePath, "/")
	if runtime.GOOS == "windows" && strings.ContainsAny(archivePath, `:\`) {
		// For a colon Windows would make a file called what is before it, with a
		// data stream called what is after it, and leave that empty file there. A
		// backslash would put the file into a folder, or through a link, that the
		// backup says nothing of. Only the names that are in fullPath count.
		for p, i := fullPath, len(names)-1; i >= 0; i-- {
			last := filepath.Clean(`\` + names[i])
			last = last[strings.LastIndex(last, `\`)+1:]
			if i < len(names)-1 && filepath.Base(p) != last {
				break
			}
			if strings.Contains(names[i], `\`) {
				return fmt.Sprintf("%s: Windows does not allow a backslash in a name", names[i])
			}
			if filepath.Base(p) != last {
				break
			}
			if strings.Contains(names[i], ":") {
				return fmt.Sprintf("%s: Windows does not allow a colon in a name", names[i])
			}
			p = filepath.Dir(p)
		}
	}
	if !folder {
		if filepath.Base(fullPath) != names[len(names)-1] {
			return ""
		}
		fullPath, names = filepath.Dir(fullPath), names[:len(names)-1]
	}
	return pr.throughOtherLink(names, fullPath)
}

// LinkInPlaceOf says why nothing can be restored into folder, which a restore
// makes for one folder of the backup and calls after it: a link is there whose
// name differs only in case (throughOtherLink). "" when it can.
func LinkInPlaceOf(folder string) string {
	if !caseFolds {
		return ""
	}
	return new(restoreNames).throughOtherLink([]string{filepath.Base(folder)}, folder)
}

// throughOtherLink says why nothing can go into dir, whose last names are those
// of the archive: one of them leads to a link that is at the destination under a
// name that differs only in case. That is another thing than the folder of the
// backup, and what it leads to may be anywhere. A link of the very same name is
// followed: someone may have moved the folder and put a link in its place;
// with a link guard (SetLinkGuard) only when the guard allows it. The folders
// are looked at from the top down, so nothing below a refused link is.
func (pr *restoreNames) throughOtherLink(names []string, dir string) string {
	if len(names) == 0 || filepath.Base(dir) != names[len(names)-1] {
		return pr.rootThroughLink(dir, len(names) == 0)
	}
	if why, ok := pr.foldersSeen[dir]; ok {
		return why
	}
	why := pr.throughOtherLink(names[:len(names)-1], filepath.Dir(dir))
	if why == "" {
		name := names[len(names)-1]
		if fi, err := os.Lstat(OSPath(dir)); err == nil && isLinkEntry(dir, fi) {
			if !isShortNameOfAnother(dir) {
				if there := nameOnDisk(OSPath(dir)); there == "" {
					// Its name cannot be read (no right to list the folder): it
					// may be another, so nothing goes through it.
					why = fmt.Sprintf("a link is in the place of the folder %s and its own name cannot be read, so nothing is written through it: restore to another folder", name)
				} else if storedForm(there) != storedForm(name) {
					why = fmt.Sprintf("the link %s is in the place of the folder %s (the two names differ only in case), and nothing is written through it: restore to another folder", there, name)
				}
			}
			if why == "" && pr.linkGuard != nil {
				if g := pr.linkGuard(dir); g != "" {
					why = fmt.Sprintf("a link is in the place of the folder %s, and %s", name, g)
				}
			}
		}
	}
	if pr.foldersSeen == nil || len(pr.foldersSeen) >= caseDirsKept {
		pr.foldersSeen = make(map[string]string)
	}
	pr.foldersSeen[dir] = why
	return why
}

// rootThroughLink is the link guard's word on the folder above the archive's
// own names: the archive's place (such as <destination>\<folder name>, which
// the restore makes) when atRoot, else a folder whose name the restore
// changed. A link at the archive's place is asked about as one below it is;
// the other is given to the guard whole, as the folders above it were not
// looked at name by name. Without a guard: "".
func (pr *restoreNames) rootThroughLink(dir string, atRoot bool) string {
	if pr.linkGuard == nil || dir == "" {
		return ""
	}
	if why, ok := pr.foldersSeen[dir]; ok {
		return why
	}
	why := ""
	if !atRoot {
		if g := pr.linkGuard(dir); g != "" {
			why = fmt.Sprintf("%s: %s", dir, g)
		}
	} else if fi, err := os.Lstat(OSPath(dir)); err == nil && isLinkEntry(dir, fi) {
		if g := pr.linkGuard(dir); g != "" {
			why = fmt.Sprintf("a link is in the place of the folder %s, and %s", filepath.Base(dir), g)
		}
	}
	if pr.foldersSeen == nil || len(pr.foldersSeen) >= caseDirsKept {
		pr.foldersSeen = make(map[string]string)
	}
	pr.foldersSeen[dir] = why
	return why
}

// inTheWay says why the file or hard link of an archive entry cannot be made at
// fullPath, whose folder is there: another entry of this restore has the place,
// or, without overwrite, something is there already (expected: it is kept).
// Called from the walk, never from a worker.
func (pr *restoreNames) inTheWay(archivePath, fullPath string, overwrite bool) (why string, expected bool) {
	// Failed, with the reason, not "already there".
	if why := pr.caseClash(fullPath); why != "" {
		return why, false
	}
	if pr.efsNameTaken(fullPath) {
		return efsNameClash(fullPath), false
	}
	if overwrite || pr.wroteBefore(fullPath) {
		return "", false
	}
	fi, err := os.Lstat(OSPath(fullPath))
	if err != nil {
		return "", false
	}
	if isShortNameOfAnother(fullPath) {
		// A worker has placed that file since shortNameInWay was asked.
		return pr.shortNameInWay(archivePath, fullPath), false
	}
	if fi.IsDir() {
		// Not the entry from an earlier restore: it is nowhere.
		return folderInTheWay(fullPath), false
	}
	pr.noteCaseKept(fullPath)
	return "already exists", true
}

func folderInTheWay(fullPath string) string {
	name := filepath.Base(fullPath)
	if there := nameOnDisk(OSPath(fullPath)); storedForm(there) == storedForm(name) && there != name {
		return fmt.Sprintf("the folder %s is in its place (the two names differ only in how their accents are stored): restore one of them to another folder", there)
	} else if there != "" && there != name {
		return fmt.Sprintf("the folder %s is in its place (%s and %s differ only in case): restore one of them to another folder", there, name, there)
	}
	return "a folder already exists at this path"
}

// takenByAnother reports whether what is at fullPath is there for another
// entry of this restore, or has it only as its short name: the extraction
// must see the entry then, to make room or to report it.
func (pr *restoreNames) takenByAnother(fullPath string) bool {
	_, clash := pr.clashes(fullPath)
	return clash || isShortNameOfAnother(fullPath) || pr.efsNameTaken(fullPath) || pr.wroteBefore(fullPath)
}

// forgetNames drops what is known of the files made so far: at the start and
// the end of an extraction, and when its walk starts again.
func (pr *restoreNames) forgetNames() {
	pr.caseNames, pr.foldersSeen, pr.clashesNamed = nil, nil, 0
	pr.efsMu.Lock()
	pr.efsNames = nil
	pr.efsMu.Unlock()
}

// spelledAs returns dir with its names in the case they have in onDisk, the
// same folder's path as the system gives it. The two may start differently (a
// drive, a short name), so they are compared from the end, and a name that is
// another one altogether is left.
func spelledAs(dir, onDisk string) string {
	const seps = `\/` // Windows paths
	out := ""
	for {
		i, j := strings.LastIndexAny(dir, seps), strings.LastIndexAny(onDisk, seps)
		if i < 0 || j < 0 {
			return dir + out
		}
		name := dir[i+1:]
		if n := onDisk[j+1:]; foldName(n) == foldName(name) {
			name = n
		}
		out = dir[i:i+1] + name + out
		dir, onDisk = dir[:i], onDisk[:j]
	}
}

// caseClashNote says why this cannot be made in dir next to written, which
// differs from it only in case.
func caseClashNote(dir, this, written string) string {
	if storedForm(this) == storedForm(written) {
		return fmt.Sprintf("another file or folder of this restore is called %s too, with the accents stored in another way, and they are one name here: restore one of them to another folder", written)
	}
	dir = filepath.Clean(dir) // no separator at the end, but for a drive
	return fmt.Sprintf("%s and %s differ only in case and this folder is not case-sensitive: restore one of them to another folder%s", this, written, caseElse(dir))
}

// noteCaseName records that this restore is about to make fullPath, whose
// folder is there.
func (pr *restoreNames) noteCaseName(fullPath string) { pr.noteCase(fullPath, 0) }

// noteCaseKept records that fullPath was there already and is kept for its
// entry: another entry with the same place is a clash all the same, but the file
// is not one this restore made.
func (pr *restoreNames) noteCaseKept(fullPath string) { pr.noteCase(fullPath, caseKept) }

// caseKept is the bit of a caseNames value that says so; the hash is the rest.
const caseKept = 1

func (pr *restoreNames) pathHash(path string) uint64 {
	return maphash.String(pr.caseSeed, path) &^ caseKept
}

func (pr *restoreNames) noteCase(fullPath string, kept uint64) {
	if !caseFolds {
		return
	}
	if pr.caseNames == nil {
		pr.caseNames = make(map[uint64]uint64)
		pr.caseDirs = nil
		pr.caseSeed = maphash.MakeSeed()
	}
	k := pr.casePlace(fullPath)
	if _, ok := pr.caseNames[k]; !ok {
		pr.caseNames[k] = pr.pathHash(fullPath) | kept
	}
}
