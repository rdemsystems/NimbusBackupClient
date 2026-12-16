//go:build linux

package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func init() { applySynoOS = linuxApplySyno }

// linuxApplySyno puts back what a backup on a Synology volume with ACLs
// recorded of one restored file or folder, before its other extended
// attributes: its archive bits, then (DSM ignores it before has_ACL is set)
// its own ACL (synoWanted). It looks at nothing but the item and the volume.
//
// Off a volume where the calls can be made nothing is set; an entry that was
// in ACL mode is counted for the summary line. With ACLs left out
// (-ignore-acls) neither bits nor ACL: an entry the extraction kept stays in
// ACL mode, inheriting; one it closed (synoDecide), and a kept folder that a
// restore not run as root had to open (PXARExtractedFile.Unlocked, given its
// recorded mode back by FinishDirs), are put in ACL mode, inheriting
// (synoNewEntry). So is an entry that only inherited but was closed because
// the folder it went into had just been closed (PXARExtractedFile.SynoInherit),
// also when the backup recorded no bits for it. An entry kept without a chmod
// that was in Linux mode after all (only its bits tell) gets its mode here.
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
	wasACLMode := it.Entry.SynoBits == 0 || it.Entry.SynoBits&SynoBitACLMode != 0
	if plan.bits == 0 {
		switch {
		case it.File.KeepACLMode && !wasACLMode:
			return chmodKept(it, opt)
		case it.File.KeepACLMode && it.File.Unlocked && wasACLMode,
			!it.File.KeepACLMode && (recorded.bits != 0 || it.File.SynoInherit):
			plan.bits = synoNewEntry
		default:
			return nil
		}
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

// chmodKept gives an entry the extraction kept from a chmod (it looked like
// one in ACL mode) the mode it would have had: the recorded one, or with
// permissions left out the one a new file or folder gets under the umask.
func chmodKept(it FileMetaItem, opt FileMetaApplyOptions) error {
	mode := posixFileMode(it.File.RawMode)
	if !opt.Attrs {
		mask := syscall.Umask(0)
		syscall.Umask(mask)
		mode = 0o666
		if it.File.IsDir {
			mode = 0o777
		}
		mode &^= os.FileMode(mask)
	}
	if err := os.Chmod(it.Path, mode); err != nil {
		return fmt.Errorf("mode not set: %w", err)
	}
	return nil
}
