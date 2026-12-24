//go:build windows

package pbscommon

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows"
)

// The Windows details of the side-car: NTFS permissions, file attributes and
// creation times, of files, folders and links (a link's own, never its
// target's).

var procAdjustTokenPrivilegesApply = windows.NewLazySystemDLL("advapi32.dll").NewProc("AdjustTokenPrivileges")

// restorePrivileges switches on, once per process, the privileges that let
// an elevated restore put back any recorded owner (SeRestorePrivilege) and
// take over files it does not own (SeTakeOwnershipPrivilege). Windows holds
// them disabled even for an administrator; without them SetNamedSecurityInfo
// refuses an owner other than the restoring account or its groups ("This
// security ID may not be assigned as the owner of this object").
//
// SeSecurityPrivilege is switched on too, for the audit list (SACL), and
// SeRelabelPrivilege, which a mandatory integrity label above the restoring
// process's own level needs: a privilege the token does not hold is simply not
// enabled.
var restorePrivileges = sync.OnceFunc(func() {
	for _, name := range []string{"SeRestorePrivilege", "SeTakeOwnershipPrivilege", "SeRelabelPrivilege"} {
		_ = enablePrivilege(name)
	}
	EnableSecurityPrivilege()
})

// ApplyCreationTime sets a restored file's or folder's creation time to the
// captured FILETIME (0 = not captured, left alone). Only the creation time is
// written; the modification time the extraction set stays as it is.
func ApplyCreationTime(destPath string, created int64) error {
	return applyFileTimes(destPath, created, 0)
}

// applyFileTimes sets a restored file's or folder's creation and last access
// times to the captured FILETIMEs (0 = not captured, left alone). The
// modification time the extraction set stays as it is.
func applyFileTimes(destPath string, created, accessed int64) error {
	if created <= 0 && accessed <= 0 {
		return nil
	}
	p, err := windows.UTF16PtrFromString(APIPath(destPath))
	if err != nil {
		return err
	}
	// BACKUP_SEMANTICS opens folders too; OPEN_REPARSE_POINT sets the link's
	// own time, not its target's.
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return fmt.Errorf("open for creation time: %w", err)
	}
	defer windows.CloseHandle(h)
	var ct, at *windows.Filetime
	if created > 0 {
		ct = &windows.Filetime{LowDateTime: uint32(created), HighDateTime: uint32(created >> 32)}
	}
	if accessed > 0 {
		at = &windows.Filetime{LowDateTime: uint32(accessed), HighDateTime: uint32(accessed >> 32)}
	}
	if err := windows.SetFileTime(h, ct, at, nil); err != nil {
		return fmt.Errorf("SetFileTime: %w", err)
	}
	return nil
}

// applyEntryCreationTime puts back an entry's recorded creation and last
// access times.
func applyEntryCreationTime(destPath string, e FileMetaEntry) error {
	return applyFileTimes(destPath, e.Created, e.Accessed)
}

// ApplyFileAttributes sets the attributes a restore puts back (settableAttrs):
// read-only, hidden, system, archive and the like, and pinned or unpinned for a
// cloud file. The others (compressed, encrypted, sparse, reparse, recall)
// describe how NTFS stored the file and are not set this way.
func ApplyFileAttributes(path string, attrs uint32) {
	a := settableAttrs(attrs)
	if a == 0 {
		a = 0x80 // FILE_ATTRIBUTE_NORMAL
	}
	if p, err := windows.UTF16PtrFromString(APIPath(path)); err == nil {
		// Only when they differ: most restored files have them already (the
		// archive attribute a new file gets), and a set is a write to the file
		// system's records for each of millions of files.
		reapplyFileAttributes(p, a)
	}
}

// reapplyFileAttributes sets the attributes again when they no longer are what
// was put back (a change of permissions marks the file as changed: archive). It
// reports whether they are as wanted now.
func reapplyFileAttributes(p *uint16, want uint32) bool {
	cur, err := windows.GetFileAttributes(p)
	if err != nil {
		return false
	}
	return settableAttrs(cur) == settableAttrs(want) || windows.SetFileAttributes(p, want) == nil
}

// ApplyLinkAttributes sets the attributes of a link itself, not its target.
func ApplyLinkAttributes(path string, attrs uint32) {
	_ = SetLinkAttributes(path, attrs)
}

// ApplySidecarSecurity restores a single file's, folder's or link's captured
// attributes (opt.Attrs) and security descriptor, owner, group and DACL
// (opt.ACLs). Best effort: a missing SDDL is nothing to do; an SDDL that
// cannot be parsed or set is returned for the log. When the recorded owner
// cannot be set here (not elevated, or an account this computer does not
// know), the permissions are still put back and ErrFileMetaOwnerKept is
// returned.
func ApplySidecarSecurity(destPath string, entry FileMetaEntry, sddls []string, opt FileMetaApplyOptions) error {
	// A name Windows takes for a device (com1, nul.txt) is only reached in
	// the \\?\ form; every call below hands the path to Windows.
	destPath = OSPath(destPath)
	// The form for the Windows functions called directly below: also \\?\
	// for a long path. Messages keep destPath.
	apiDest := APIPath(destPath)
	sddl := ""
	if opt.ACLs && entry.SDDLIdx >= 0 && entry.SDDLIdx < len(sddls) {
		sddl = sddls[entry.SDDLIdx]
	}
	// One open of the file for what the checks below need in most cases: its
	// attributes (whether it is a link, whether they are as recorded) and its
	// owner, group and access list as stored (probeEntry).
	var pr *entryProbe
	if entry.Link == nil {
		pr = probeEntry(apiDest, sddl)
	}
	// A link's own details, never its target's: also for a link whose backup
	// recorded no link details (an older one), which would otherwise be
	// followed to the target. Only a reparse point can be one.
	isLink := entry.Link != nil || (pr == nil || pr.attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0) && isLinkPath(destPath)
	if sddl != "" && !isLink && (pr.securityAsRecorded() || securityAsRecorded(destPath, sddl)) {
		sddl = "" // nothing to set
	}
	if opt.Attrs && entry.Attrs != 0 {
		if isLink {
			// The link's own attributes (Windows' built-in junctions are
			// hidden and system), never its target's.
			_ = SetLinkAttributes(destPath, entry.Attrs)
		} else if pathW, err := windows.UTF16PtrFromString(apiDest); err == nil {
			// Compressed, sparse and encrypted describe how NTFS stored the
			// file and are put back by their own calls, not here.
			a := settableAttrs(entry.Attrs)
			if a == 0 {
				a = windows.FILE_ATTRIBUTE_NORMAL
			}
			reapply := func() {
				if ok := reapplyFileAttributes(pathW, a); opt.notes != nil {
					opt.notes.attrsNow, opt.notes.attrsKnown = a, ok
				}
			}
			if sddl == "" {
				// No descriptor to set: the attributes only when they differ
				// (the first pass has mostly put them back already). They were
				// read a moment ago (probeEntry), and nothing has changed them.
				if pr != nil && settableAttrs(pr.attrs) == settableAttrs(a) {
					if opt.notes != nil {
						opt.notes.attrsNow, opt.notes.attrsKnown = a, true
					}
				} else {
					reapply()
				}
			} else {
				_ = windows.SetFileAttributes(pathW, a)
				// Changing the permissions below sets the archive attribute
				// again; the recorded attributes are put back once more after it.
				defer reapply()
			}
		}
	}
	if sddl == "" {
		return nil
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("parse SDDL: %w", err)
	}
	var secInfo windows.SECURITY_INFORMATION
	owner, _, err := sd.Owner()
	if err != nil {
		owner = nil
	} else if owner != nil {
		secInfo |= windows.OWNER_SECURITY_INFORMATION
	}
	group, _, err := sd.Group()
	if err != nil {
		group = nil
	} else if group != nil {
		secInfo |= windows.GROUP_SECURITY_INFORMATION
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		dacl = nil
	} else if dacl != nil {
		secInfo |= windows.DACL_SECURITY_INFORMATION
	}
	// The SACL holds two different things, which Windows reads and writes
	// apart: the audit entries (SACL_SECURITY_INFORMATION, put back only with
	// the Security privilege; without it the count is kept for one line in the
	// result) and the mandatory integrity label (LABEL_SECURITY_INFORMATION,
	// which needs no privilege to read and WRITE_OWNER to set, set last below).
	restorePrivileges()
	labelSDDL, auditSDDL := splitSACL(sddl)
	var sacl *windows.ACL
	saclSet := false
	if auditSDDL != "" {
		if asd, aerr := windows.SecurityDescriptorFromString(auditSDDL); aerr == nil {
			if s, _, serr := asd.SACL(); serr == nil && s != nil {
				entries := strings.Contains(auditSDDL, "(")
				if secPrivState.Load() == 1 {
					sacl, saclSet = s, entries
					secInfo |= windows.SACL_SECURITY_INFORMATION
					if control, _, cerr := asd.Control(); cerr == nil && control&windows.SE_SACL_PROTECTED != 0 {
						secInfo |= windows.PROTECTED_SACL_SECURITY_INFORMATION
					}
				} else if entries && opt.notes != nil {
					opt.notes.saclSkipped.Add(1)
				}
			}
		}
	}
	var labelACL *windows.ACL
	if labelSDDL != "" {
		if lsd, lerr := windows.SecurityDescriptorFromString(labelSDDL); lerr == nil {
			if l, _, serr := lsd.SACL(); serr == nil && l != nil {
				labelACL = l
			}
		}
	}
	if secInfo == 0 && labelACL == nil {
		return nil
	}
	// A DACL that did not inherit at the source must not start inheriting
	// here (the restored file would gain the destination folder's entries).
	if control, _, err := sd.Control(); err == nil && control&windows.SE_DACL_PROTECTED != 0 && secInfo&windows.DACL_SECURITY_INFORMATION != 0 {
		secInfo |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}

	asStored := secInfo&windows.DACL_SECURITY_INFORMATION != 0 && oldStyleDACL(sddl)
	set := func(si windows.SECURITY_INFORMATION, o *windows.SID) error {
		securitySets.Add(1)
		if opt.notes != nil {
			opt.notes.securitySet = true
		}
		if asStored {
			// SetNamedSecurityInfo would add what the folder above passes on
			// here to the recorded entries: more access than the file had. The
			// handle is opened first, as the owner set next may take away the
			// right to change the list.
			h, err := OpenLinkHandle(destPath, windows.READ_CONTROL|windows.WRITE_DAC)
			if err != nil {
				return err
			}
			defer windows.CloseHandle(h)
			if rest := si &^ windows.DACL_SECURITY_INFORMATION; rest != 0 {
				if isLink {
					err = setLinkSecurity(destPath, rest, o, group, nil, sacl)
				} else {
					err = windows.SetNamedSecurityInfo(apiDest, windows.SE_FILE_OBJECT, rest, o, group, nil, sacl)
				}
				if err != nil {
					return err
				}
			}
			return windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, sd)
		}
		if isLink {
			return setLinkSecurity(destPath, si, o, group, dacl, sacl)
		}
		return windows.SetNamedSecurityInfo(apiDest, windows.SE_FILE_OBJECT, si, o, group, dacl, sacl)
	}
	saclDone := func() {
		if saclSet && opt.notes != nil {
			opt.notes.saclApplied.Add(1)
		}
	}
	// The label goes on last: a label above the restoring process's level
	// would stop it changing the rest, and the folder it sits on is changed by
	// the passes before it is relabelled.
	labelDone := func() {
		if labelACL == nil {
			return
		}
		var lerr error
		if opt.notes != nil {
			opt.notes.securitySet = true
		}
		if isLink {
			lerr = setLinkSecurity(destPath, labelSecurityInformation, nil, nil, nil, labelACL)
		} else {
			lerr = windows.SetNamedSecurityInfo(apiDest, windows.SE_FILE_OBJECT, labelSecurityInformation, nil, nil, nil, labelACL)
		}
		if opt.notes == nil {
			return
		}
		if lerr != nil {
			opt.notes.labelFailed.Add(1)
			opt.notes.labelErr.CompareAndSwap(nil, strings.TrimPrefix(destPath, `\\?\`)+": "+lerr.Error())
		} else {
			opt.notes.labelApplied.Add(1)
		}
	}
	if secInfo == 0 {
		labelDone()
		return nil
	}
	err = set(secInfo, owner)
	if err != nil && saclSet {
		// The audit list could not be set: put the rest back without it.
		if opt.notes != nil {
			opt.notes.saclFailed.Add(1)
			opt.notes.saclErr.CompareAndSwap(nil, err.Error())
		}
		saclSet, sacl = false, nil
		secInfo &^= windows.SACL_SECURITY_INFORMATION | windows.PROTECTED_SACL_SECURITY_INFORMATION
		err = set(secInfo, owner)
	}
	if err != nil && secInfo&windows.OWNER_SECURITY_INFORMATION != 0 &&
		(errors.Is(err, windows.ERROR_INVALID_OWNER) || errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD)) {
		// The recorded owner cannot be set here. Put the permissions back
		// anyway and leave the owner as the restoring account.
		if err2 := set(secInfo&^windows.OWNER_SECURITY_INFORMATION, nil); err2 == nil {
			saclDone()
			labelDone()
			return fmt.Errorf("%w (%s): %v", ErrFileMetaOwnerKept, owner.String(), err)
		}
	}
	if err != nil {
		labelDone()
		return fmt.Errorf("SetNamedSecurityInfo: %w", err)
	}
	saclDone()
	labelDone()
	return nil
}

// securitySets counts the descriptors ApplySidecarSecurity sets (tests).
var securitySets atomic.Int64

// securityAsRecorded reports whether path already has the owner, group and
// access list sddl records, and sddl records no audit entries or integrity
// label (those are always put back): then there is nothing to set.
//
// A restore into a new folder gives most files and folders the permissions
// they had, as they inherit them, and SetNamedSecurityInfo on a folder makes
// Windows go through everything inside it to pass on what it inherits, even
// when nothing changes. With the folders set first, each file was gone
// through once for every folder above it: the pass took over an hour for 5
// million files four folders deep (issue #180). Reading a descriptor is one
// open of the file.
//
// A list that does not say whether its entries were inherited (no AI flag: made
// by an older program, or inside a folder that is like that) is described in
// two ways. Windows works it out from the folder above and returns entries
// marked as inherited, or the list as protected; asked for the integrity label
// too, some builds of Windows return the list as it is stored and others still
// the first. A backup asks for the label, so such a record is compared with
// both.
func securityAsRecorded(path, sddl string) bool {
	want, ok := recordedOGD(sddl)
	if !ok {
		return false
	}
	path = APIPath(path)
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, ogdParts)
	if err != nil || sd == nil {
		return false
	}
	if sd.String() == want {
		return true
	}
	flags, _, _ := strings.Cut(want[strings.Index(want, "D:")+2:], "(")
	if strings.Contains(flags, "AI") {
		return false // only described one way
	}
	sd, err = windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, ogdParts|labelSecurityInformation)
	if err != nil || sd == nil {
		return false
	}
	have := sd.String()
	if i := saclStart(have); i >= 0 {
		have = have[:i] // a label it has here: none was recorded to put back
	}
	return have == want
}

// ogdParts is what securityAsRecorded compares: owner, group and access list.
const ogdParts = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION

// entryProbe is what one open of a restored file or folder tells the
// permission pass: its attributes, and whether its owner, group and access
// list are as recorded, as stored (asRecorded).
type entryProbe struct {
	attrs      uint32
	asRecorded bool
}

// probeEntry opens path once, without following a link, for its attributes
// and, when sddl records something securityAsRecorded can compare, its owner,
// group and access list (the handle's descriptor: as stored, which is how a
// backup reads them). nil when it does not open; the callers then look by
// path, as before.
//
// Each look by path costs a lookup of every folder of the path: the pass made
// three for each file (whether it is a link, its descriptor, its attributes),
// about 100 us a file, nearly all of the pass for a restore of many files
// already as recorded. One open is about a third of that.
func probeEntry(path, sddl string) *entryProbe {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	want, compare := "", false
	if sddl != "" {
		want, compare = recordedOGD(sddl)
	}
	access := uint32(windows.FILE_READ_ATTRIBUTES)
	if compare {
		access |= windows.READ_CONTROL
	}
	h, err := windows.CreateFile(p, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(h)
	var bi windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &bi) != nil {
		return nil
	}
	pr := &entryProbe{attrs: bi.FileAttributes}
	if compare && bi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		if sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, ogdParts); err == nil && sd != nil {
			pr.asRecorded = sd.String() == want
		}
	}
	return pr
}

// securityAsRecorded reports whether the probe found the owner, group and
// access list as recorded. False for a nil probe, and when they differ as
// stored: securityAsRecorded by path then compares the other ways Windows
// describes them.
func (pr *entryProbe) securityAsRecorded() bool { return pr != nil && pr.asRecorded }

// setLinkSecurity puts a security descriptor on a link itself, through a
// handle opened on the link: SetNamedSecurityInfo would follow it and change
// the target's permissions instead.
func setLinkSecurity(path string, si windows.SECURITY_INFORMATION, owner, group *windows.SID, dacl, sacl *windows.ACL) error {
	access := uint32(windows.READ_CONTROL | windows.WRITE_DAC)
	if si&windows.SACL_SECURITY_INFORMATION != 0 {
		access |= windows.ACCESS_SYSTEM_SECURITY
	}
	if si&(windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|labelSecurityInformation) != 0 {
		access |= windows.WRITE_OWNER
	}
	h, err := OpenLinkHandle(path, access)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, si, owner, group, dacl, sacl)
}
