//go:build freebsd || netbsd || solaris

package pbscommon

import (
	"fmt"
	"sort"
	"strings"
)

// The side-car's details on FreeBSD, NetBSD and Solaris: the extended
// attributes the archive could not carry and NFSv4 ACLs (see
// filemeta_xattr_bsdsol.go). Windows and macOS details have no meaning here.

func ApplyCreationTime(string, int64) error { return nil }

func applyEntryCreationTime(string, FileMetaEntry) error { return nil }

func ApplyFileAttributes(string, uint32) {}

func ApplyLinkAttributes(string, uint32) {}

// ApplySidecarSecurity puts back the recorded attributes (opt.Xattrs) and the
// NFSv4 ACL (opt.ACLs), the ACL last: it may take away the right to change
// the rest. An NFSv4 ACL recorded by another kind of system is left out with
// a note, and so are a Linux backup's side-car attributes.
func ApplySidecarSecurity(destPath string, entry FileMetaEntry, sddls []string, opt FileMetaApplyOptions) error {
	if entry.Link != nil {
		return nil
	}
	var errs []string
	if opt.Xattrs && len(entry.OSXattrs) > 0 {
		names := make([]string, 0, len(entry.OSXattrs))
		for n := range entry.OSXattrs {
			names = append(names, n)
		}
		sort.Strings(names)
		errs = append(errs, applyOSSidecarXattrs(destPath, names, entry.OSXattrs)...)
	}
	if (opt.ACLs || opt.Xattrs) && len(entry.Xattrs) > 0 {
		errs = append(errs, fmt.Sprintf("%d Linux extended attributes of the metadata file not restored here", len(entry.Xattrs)))
	}
	if opt.ACLs && entry.NFS4ACL != nil {
		if entry.NFS4ACL.Kind != nfs4KindHere {
			errs = append(errs, fmt.Sprintf("NFSv4 ACL not restored: recorded on another kind of system (%s)", entry.NFS4ACL.Kind))
		} else if err := applyNFS4ACL(destPath, entry.NFS4ACL); err != nil {
			errs = append(errs, "NFSv4 ACL not restored: "+err.Error())
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}
