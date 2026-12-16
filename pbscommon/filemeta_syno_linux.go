//go:build linux

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func init() { applySynoOS = linuxApplySyno }

// linuxApplySyno puts back what a backup on a Synology volume with ACLs
// recorded of one restored file or folder, before its other extended
// attributes: its archive bits, then (DSM ignores it before has_ACL is set)
// its own ACL (synoWanted). The items come folders first, the restore's top
// folder before all, so a folder's bits are set before what is in it.
//
// Off a volume where the calls can be made nothing is set; an entry that was
// in ACL mode is counted for the summary line. With ACLs left out
// (-ignore-acls) neither bits nor ACL: an entry the extraction kept stays in
// ACL mode, inheriting; one it closed (PXARExtractedFile.SynoClosed), and a
// kept folder that a restore not run as root had to open
// (PXARExtractedFile.Unlocked, given its recorded mode back by FinishDirs),
// are put in ACL mode, inheriting (synoNewEntry). So is an entry closed that
// only inherited in a backup made before the bits were recorded.
//
// Inheritance is never turned on, nor left on for an entry kept in ACL mode,
// when the folder the entry is in is in Linux mode: DSM would give it ACL
// entries made from that folder's mode, more than it had. Such an entry is
// given its recorded mode (closed) and counted as not put back.
func linuxApplySyno(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error {
	if it.IsLink() {
		return nil
	}
	st, _ := synoSys.mountState(it.Path)
	if st != synoOK {
		if !opt.ACLs || synoWanted(it).bits == 0 {
			return nil
		}
		switch st {
		case synoUnsupported, synoUnknown:
			n.synoUnsupported.Add(1)
		case synoOtherCPU:
			n.synoOtherCPU.Add(1)
		default:
			n.synoElsewhere.Add(1)
		}
		return nil
	}
	recorded := synoWanted(it)
	plan := recorded
	if !opt.ACLs {
		plan = synoPlan{}
	}
	if plan.bits == 0 && plan.missing == "" {
		switch {
		case it.File.KeepACLMode && it.File.Unlocked,
			!it.File.KeepACLMode && (recorded.bits != 0 || synoOldInherits(it)):
			plan.bits = synoNewEntry
		case !it.File.KeepACLMode:
			return nil
		}
	}
	// A kept entry inherits already; one to be given inheritance would.
	inherits := plan.bits&SynoBitInherit != 0 || plan.bits == 0 && it.File.KeepACLMode
	if inherits && !n.synoDirInACLMode(filepath.Dir(it.Path)) {
		return synoLeaveClosed(it, opt, n)
	}
	if plan.bits == 0 {
		if plan.missing != "" {
			n.synoFailed.Add(1)
			return errors.New("Synology permissions: " + plan.missing)
		}
		return nil
	}
	fi, err := os.Lstat(it.Path)
	if err != nil {
		n.synoFailed.Add(1)
		return fmt.Errorf("Synology permissions not restored: %w", err)
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		return nil
	}
	if err := synoSys.setArchiveBits(it.Path, fi.IsDir(), plan.bits); err != nil {
		n.synoFailed.Add(1)
		return fmt.Errorf("Synology ACL mode (archive bits %#x) not set: %w", plan.bits, err)
	}
	if fi.IsDir() {
		n.synoDirSet(it.Path, plan.bits&SynoBitACLMode != 0)
	}
	if plan.writeACL {
		if err := synoSys.setACL(it.Path, plan.acl); err != nil {
			n.synoFailed.Add(1)
			return fmt.Errorf("Synology ACL not restored: %w", err)
		}
	}
	switch {
	case !opt.ACLs:
	case plan.missing != "":
		n.synoFailed.Add(1)
		return errors.New("Synology permissions: " + plan.missing)
	default:
		n.synoApplied.Add(1)
	}
	return nil
}

// synoOldInherits reports whether an entry closed by the extraction only
// inherited in a backup made before the archive bits were recorded: mode
// 000, neither bits nor a Synology ACL.
func synoOldInherits(it FileMetaItem) bool {
	return it.File.SynoClosed && it.Entry.SynoBits == 0 && !hasSynoACL(&it.Entry) && it.File.RawMode&0o7777 == 0
}

// synoDirInACLMode reports whether the folder dir is in Synology ACL mode
// now: as this apply last set it, or read.
func (n *applyNotes) synoDirInACLMode(dir string) bool {
	n.synoMu.Lock()
	in, ok := n.synoDirs[dir]
	n.synoMu.Unlock()
	if ok {
		return in
	}
	in = synoInACLMode(dir)
	n.synoDirSet(dir, in)
	return in
}

func (n *applyNotes) synoDirSet(dir string, in bool) {
	n.synoMu.Lock()
	if n.synoDirs == nil || len(n.synoDirs) >= synoParentsKept {
		n.synoDirs = map[string]bool{}
	}
	n.synoDirs[dir] = in
	n.synoMu.Unlock()
}

// synoLeaveClosed closes an entry that would inherit from a folder in Linux
// mode: mode 000 (synoClosedMode, whatever its recorded mode, which for an
// entry in ACL mode can be 777), which takes it out of ACL mode, and reports
// it as not put back.
func synoLeaveClosed(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error {
	if err := os.Chmod(it.Path, posixFileMode(synoClosedMode(it.File.RawMode))); err != nil {
		n.synoFailed.Add(1)
		return fmt.Errorf("Synology permissions not put back, and it could not be closed (mode 000) either: %w", err)
	}
	if it.File.IsDir {
		n.synoDirSet(it.Path, false)
	}
	if opt.ACLs {
		n.synoFailed.Add(1)
	}
	return errors.New("Synology permissions not put back: the folder it is in is in Linux mode, where inheriting would give it access made from that folder's mode, so it is closed (mode 000, Linux mode) instead")
}
