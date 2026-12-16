//go:build linux

package pbscommon

import (
	"fmt"
	"os"
	"syscall"
)

func init() { applySynoOS = linuxApplySyno }

// linuxApplySyno puts back what a backup on a Synology volume with ACLs
// recorded of one restored file or folder, before its other extended
// attributes: its archive bits, then (DSM ignores it before has_ACL is set)
// its own ACL. With ACLs left out (-ignore-acls) neither: the entry stays in
// ACL mode, inheriting from the folder it is restored into. On a volume
// without Synology ACLs nothing can be set; the entry is counted for the
// summary line. An entry the extraction left without a chmod (mode 000) that
// was in Linux mode after all gets its mode here.
func linuxApplySyno(it FileMetaItem, opt FileMetaApplyOptions, n *applyNotes) error {
	if it.IsLink() {
		return nil
	}
	bits, acl, hasACL := synoWanted(it)
	if bits == 0 {
		if it.File.KeepACLMode && it.Entry.SynoBits != 0 {
			return chmodKept(it, opt)
		}
		return nil
	}
	if !opt.ACLs {
		return nil
	}
	if !synoSys.aclMount(it.Path) {
		n.synoElsewhere.Add(1)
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
	if err := synoSys.setArchiveBits(it.Path, fi.IsDir(), bits); err != nil {
		n.synoFailed.Add(1)
		return fmt.Errorf("Synology ACL mode (archive bits %#x) not set: %w", bits, err)
	}
	if hasACL {
		if err := synoSys.setACL(it.Path, acl); err != nil {
			n.synoFailed.Add(1)
			return fmt.Errorf("Synology ACL not restored: %w", err)
		}
	}
	n.synoApplied.Add(1)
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
