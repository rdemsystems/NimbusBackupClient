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
// its own ACL (synoWanted). With ACLs left out (-ignore-acls) neither: the
// entry stays in ACL mode, inheriting from the folder it is restored into. On
// a volume where the calls cannot be made nothing is set; the entry is
// counted for the summary line. An entry the extraction left without a chmod
// (mode 000) that was in Linux mode after all gets its mode here.
//
// A folder kept in ACL mode that a restore not run as root had to open to
// write into (PXARExtractedFile.Unlocked: the chmod took it out of ACL mode,
// and FinishDirs gave it its recorded mode back) is put back into ACL mode
// here: with its recorded bits, or inheriting (synoNewEntry) when there are
// none to set.
func linuxApplySyno(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error {
	if it.IsLink() {
		return nil
	}
	plan := synoWanted(it)
	if !opt.ACLs {
		plan = synoPlan{}
	}
	wasACLMode := it.Entry.SynoBits == 0 || it.Entry.SynoBits&SynoBitACLMode != 0
	if plan.bits == 0 && it.File.KeepACLMode && it.File.Unlocked && wasACLMode {
		plan.bits = synoNewEntry
	}
	if plan.bits == 0 && plan.missing == "" {
		if it.File.KeepACLMode && !wasACLMode {
			return chmodKept(it, opt)
		}
		return nil
	}
	switch st, _ := synoSys.mountState(it.Path); {
	case st == synoOK:
	case !opt.ACLs:
		return nil
	case st == synoUnsupported:
		n.synoUnsupported.Add(1)
		return nil
	case st == synoOtherCPU:
		n.synoOtherCPU.Add(1)
		return nil
	default:
		n.synoElsewhere.Add(1)
		return nil
	}
	if plan.bits == 0 { // nothing to set, only to report
		n.synoFailed.Add(1)
		return errors.New("Synology permissions: " + plan.missing)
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
