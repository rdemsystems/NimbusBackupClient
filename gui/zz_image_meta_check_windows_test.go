//go:build windows

package main

// The comparison of a folder restored from a disk image with the folder it was
// backed up from, element by element, for TestLiveImageMeta. The text window's
// copy of this file is tui/zz_image_meta_check_windows_test.go: keep them the
// same apart from the package line.

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"pbscommon"
)

// metaWant says which details the restore under test was asked to put back.
type metaWant struct {
	ACLs, Owners, Streams, EAs, Attrs, Times bool
}

type elemTally struct {
	ok, bad int
	first   string
}

// metaTally counts, per element, the files and folders that came back right
// (or, for a detail left out on purpose, correctly left out).
type metaTally map[string]*elemTally

func (m metaTally) rec(elem string, ok bool, format string, args ...any) {
	e := m[elem]
	if e == nil {
		e = &elemTally{}
		m[elem] = e
	}
	if ok {
		e.ok++
		return
	}
	e.bad++
	if e.first == "" {
		e.first = fmt.Sprintf(format, args...)
	}
}

// report logs one line per element and fails the test for each element with a
// wrong item. need lists elements that must have been looked at.
func (m metaTally) report(t *testing.T, variant string, need ...string) {
	t.Helper()
	var names []string
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		e := m[k]
		status := "OK"
		if e.bad > 0 {
			status = "FAIL " + e.first
		}
		t.Logf("RESULT %-22s %-26s checked %2d  %s", variant, k, e.ok+e.bad, status)
		if e.bad > 0 {
			t.Errorf("%s: %s: %d wrong, for example %s", variant, k, e.bad, e.first)
		}
	}
	for _, k := range need {
		if m[k] == nil {
			t.Errorf("%s: nothing was checked for %s (the source folder lacks it?)", variant, k)
		}
	}
}

func winAttrs(p string) uint32 {
	pw, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0
	}
	a, err := windows.GetFileAttributes(pw)
	if err != nil {
		return 0
	}
	return a
}

// creationTime reads a file's own creation time (a link's, not its target's).
func creationTime(p string) (time.Time, bool) {
	pw, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return time.Time{}, false
	}
	h, err := windows.CreateFile(pw, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return time.Time{}, false
	}
	defer windows.CloseHandle(h)
	var bi windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &bi) != nil {
		return time.Time{}, false
	}
	return time.Unix(0, bi.CreationTime.Nanoseconds()), true
}

// secInfo returns the owner SID and the DACL as SDDL of a file or folder.
func secInfo(p string) (owner, dacl string, ok bool) {
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", "", false
	}
	o, _, err := sd.Owner()
	if err != nil || o == nil {
		return "", "", false
	}
	s := sd.String()
	i := strings.Index(s, "D:")
	if i < 0 {
		return o.String(), "", true
	}
	return o.String(), s[i:], true
}

// explicitACEs is the DACL with the inherited entries (flag ID) taken out and
// the auto-inherit flags dropped: what the file sets itself, and whether it is
// protected.
func explicitACEs(dacl string) string {
	head := ""
	if i := strings.IndexByte(dacl, '('); i > 0 {
		head, dacl = dacl[:i], dacl[i:]
	}
	protected := strings.Contains(head, "P")
	var out strings.Builder
	if protected {
		out.WriteString("P")
	}
	for _, part := range strings.SplitAfter(dacl, ")") {
		open := strings.IndexByte(part, '(')
		if open < 0 {
			continue
		}
		f := strings.Split(part[open+1:], ";")
		if len(f) > 1 && strings.Contains(f[1], "ID") {
			continue
		}
		out.WriteString(part)
	}
	return out.String()
}

// daclHead is the flags of an SDDL DACL ("D:PAI").
func daclHead(dacl string) string {
	if i := strings.IndexByte(dacl, '('); i > 0 {
		return dacl[:i]
	}
	return dacl
}

// aceSet lists the entries of an SDDL DACL without the inherited flag.
func aceSet(dacl string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.SplitAfter(dacl, ")") {
		open := strings.IndexByte(part, '(')
		if open < 0 {
			continue
		}
		f := strings.Split(strings.Trim(part[open:], "()"), ";")
		if len(f) > 1 {
			f[1] = strings.ReplaceAll(f[1], "ID", "")
		}
		out[strings.Join(f, ";")] = true
	}
	return out
}

// aceSubset says whether every entry of a is in b.
func aceSubset(a, b string) bool {
	bs := aceSet(b)
	for k := range aceSet(a) {
		if !bs[k] {
			return false
		}
	}
	return true
}

func fileSum(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	s := sha256.Sum256(b)
	return fmt.Sprintf("%x", s[:8]), nil
}

// allocated is the bytes a file takes on disk (a compressed or sparse file
// takes less than its length).
func allocated(p string) (int64, bool) {
	pw, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return 0, false
	}
	var hi uint32
	r, _, _ := procGetCompressedFileSize.Call(uintptr(unsafe.Pointer(pw)), uintptr(unsafe.Pointer(&hi)))
	if uint32(r) == 0xFFFFFFFF && hi == 0 {
		return 0, false
	}
	return int64(hi)<<32 | int64(uint32(r)), true
}

var procGetCompressedFileSize = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCompressedFileSizeW")

const (
	attrSettable = 0x1 | 0x2 | 0x4 | 0x20 | 0x2000 // read-only, hidden, system, archive, not content indexed
	attrSparse   = 0x200
	attrReparse  = 0x400
	attrCompress = 0x800
	attrEFS      = 0x4000
)

// checkMeta compares every file, folder and link below src with the one at the
// same place below dst. keep, when set, limits it to the paths it accepts.
func checkMeta(t *testing.T, src, dst string, w metaWant, tally metaTally, keep func(rel string) bool) {
	t.Helper()
	recent := time.Now().Add(-6 * time.Hour) // a source time older than this is told apart from "now"
	customOwner, _, _ := secInfo(filepath.Join(src, "acl", "prot.txt"))
	err := filepath.WalkDir(src, func(sp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, sp)
		if rel == "." || (keep != nil && !keep(filepath.ToSlash(rel))) {
			return nil
		}
		dp := filepath.Join(dst, rel)
		sa := winAttrs(sp)
		isLink := false
		if sa&attrReparse != 0 {
			if _, _, lerr := pbscommon.ReadWindowsLink(sp); lerr == nil {
				isLink = true
			}
		}
		if isLink {
			sl, _, _ := pbscommon.ReadWindowsLink(sp)
			dl, _, derr := pbscommon.ReadWindowsLink(dp)
			if derr != nil {
				tally.rec("link", false, "%s not made (%v)", rel, derr)
			} else {
				tally.rec("link", sl.Kind == dl.Kind && sl.Sub == dl.Sub && sl.Print == dl.Print && sl.Relative == dl.Relative,
					"%s: made as %+v, source %+v", rel, *dl, *sl)
			}
			if w.Attrs {
				tally.rec("link attributes", winAttrs(dp)&attrSettable == sa&attrSettable, "%s: attributes %#x, source %#x", rel, winAttrs(dp)&attrSettable, sa&attrSettable)
			}
			return nil
		}
		if sa&attrEFS != 0 && !d.IsDir() {
			_, serr := os.Stat(dp)
			tally.rec("efs file refused", serr != nil, "%s was written although it is encrypted", rel)
			return nil
		}
		if _, serr := os.Lstat(dp); serr != nil {
			tally.rec("content", false, "%s not restored: %v", rel, serr)
			return nil
		}
		da := winAttrs(dp)
		si, _ := os.Lstat(sp)
		di, _ := os.Lstat(dp)

		if !d.IsDir() {
			a, aerr := fileSum(sp)
			b, berr := fileSum(dp)
			tally.rec("content", aerr == nil && berr == nil && a == b, "%s differs (%v %v)", rel, aerr, berr)
		}

		// Permissions and owner.
		so, sd, sok := secInfo(sp)
		do, dd, dok := secInfo(dp)
		if sok && dok {
			sx, dx := explicitACEs(sd), explicitACEs(dd)
			if w.ACLs {
				// NTFS keeps no record of which entries were inherited, so every
				// entry of the source must be there (a file that inherits also
				// gets what its new folder passes on); a protected DACL must be
				// exactly the same and still protected.
				ok := aceSubset(sd, dd)
				if strings.Contains(daclHead(sd), "P") {
					ok = ok && aceSubset(dd, sd) && strings.Contains(daclHead(dd), "P")
				}
				tally.rec("permissions (DACL)", ok, "%s: %s, source %s", rel, dd, sd)
			} else if sx != "" {
				tally.rec("permissions left out", sx != dx, "%s got the source's DACL although they are off", rel)
			}
			if w.Owners {
				tally.rec("owner", so == do, "%s: owner %s, source %s", rel, do, so)
			} else if so == customOwner {
				tally.rec("owner left out", so != do, "%s got the source's owner although owners are off", rel)
			}
		}

		// Streams and extended attributes.
		ss, se, serr := pbscommon.ReadStreamsAndEAs(sp)
		ds, de, derr := pbscommon.ReadStreamsAndEAs(dp)
		if serr == nil && derr == nil {
			sameStreams := len(ss) == len(ds)
			if sameStreams {
				for i := range ss {
					if ss[i].Name != ds[i].Name || !bytes.Equal(ss[i].Data, ds[i].Data) {
						sameStreams = false
					}
				}
			}
			if len(ss) > 0 {
				if w.Streams {
					tally.rec("alternate data streams", sameStreams, "%s: %d streams, source %d", rel, len(ds), len(ss))
				} else {
					tally.rec("streams left out", len(ds) == 0, "%s got %d streams although they are off", rel, len(ds))
				}
			}
			sameEAs := len(se) == len(de)
			if sameEAs {
				for i := range se {
					if se[i].Name != de[i].Name || se[i].Flags != de[i].Flags || !bytes.Equal(se[i].Value, de[i].Value) {
						sameEAs = false
					}
				}
			}
			if len(se) > 0 {
				if w.EAs {
					tally.rec("extended attributes", sameEAs, "%s: %d, source %d", rel, len(de), len(se))
				} else {
					tally.rec("EAs left out", len(de) == 0, "%s got %d extended attributes although they are off", rel, len(de))
				}
			}
		}

		// Attributes (read-only, hidden, system, archive, not indexed).
		wantDefault := uint32(0x20)
		if d.IsDir() {
			wantDefault = 0
		}
		if w.Attrs {
			tally.rec("attributes", da&attrSettable == sa&attrSettable, "%s: %#x, source %#x", rel, da&attrSettable, sa&attrSettable)
		} else if sa&attrSettable != wantDefault && !(d.IsDir() && sa&attrSettable == 0x20) { // a folder that had a stream written gets the archive attribute
			tally.rec("attributes left out", da&attrSettable != sa&attrSettable, "%s got the source's attributes %#x although they are off", rel, sa&attrSettable)
		}
		if sa&attrCompress != 0 {
			if w.Attrs {
				tally.rec("compression", da&attrCompress != 0, "%s is not compressed", rel)
				if !d.IsDir() {
					al, ok := allocated(dp)
					tally.rec("compression (on disk)", ok && al < di.Size()/2, "%s takes %d bytes of %d", rel, al, di.Size())
				}
			} else {
				tally.rec("compression left out", da&attrCompress == 0, "%s is compressed although attributes are off", rel)
			}
		}
		if sa&attrSparse != 0 && !d.IsDir() {
			if w.Attrs {
				al, ok := allocated(dp)
				tally.rec("sparse flag", da&attrSparse != 0, "%s is not marked sparse", rel)
				tally.rec("sparse holes", ok && al < di.Size()/2, "%s takes %d bytes of %d", rel, al, di.Size())
			} else {
				al, ok := allocated(dp)
				tally.rec("sparse left out", da&attrSparse == 0 && ok && al >= di.Size()/2, "%s is sparse although attributes are off", rel)
			}
		}

		// Times.
		if si != nil && di != nil {
			if w.Times {
				tally.rec("modification time", si.ModTime().Equal(di.ModTime()), "%s: %v, source %v", rel, di.ModTime(), si.ModTime())
			} else if si.ModTime().Before(recent) {
				tally.rec("mtime left out", di.ModTime().After(recent), "%s has the source's time %v although times are off", rel, di.ModTime())
			}
		}
		sc, sok2 := creationTime(sp)
		dc, dok2 := creationTime(dp)
		if sok2 && dok2 {
			if w.Times {
				tally.rec("creation time", sc.Equal(dc), "%s: %v, source %v", rel, dc, sc)
			} else if sc.Before(recent) {
				tally.rec("ctime left out", dc.After(recent), "%s has the source's creation time %v although times are off", rel, dc)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", src, err)
	}
}
