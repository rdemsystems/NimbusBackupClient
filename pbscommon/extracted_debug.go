package pbscommon

import (
	"fmt"
	"strings"
	"time"
)

// DebugLine is a restored entry as debug logging tells it (the app's and
// service's debug logging, salvanza-cli restore -debug): what was put back
// (mode, owner, time, extended attributes, ACL, attributes, the Synology ACL
// mode) and what was not, or why it was skipped. Extended attributes are
// named, never their values.
func (f *PXARExtractedFile) DebugLine() string {
	if f.Skipped {
		kind := "error"
		if f.Expected {
			kind = "expected"
		}
		return fmt.Sprintf("Restore skipped (%s): %s: %s", kind, f.Path, f.SkipReason())
	}
	what := "file"
	switch {
	case f.IsDir:
		what = "folder"
	case f.Ext != nil && f.Ext.HardlinkTo != "":
		what = "hard link to " + f.Ext.HardlinkTo
	case f.Ext != nil && f.Ext.LinkTarget != "":
		what = "link to " + f.Ext.LinkTarget
		if f.Ext.LinkKind != "" {
			what += " (" + f.Ext.LinkKind + ")"
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Restored %s: %s", what, f.Path)
	if !f.IsDir {
		fmt.Fprintf(&b, ", %d bytes", f.Size)
	}
	fmt.Fprintf(&b, ", mode %04o (recorded %o), owner %d:%d, time %s", f.Mode.Perm(), f.RawMode, f.UID, f.GID,
		time.Unix(f.ModTime, int64(f.ModNanos)).UTC().Format("2006-01-02 15:04:05.000000000Z"))
	var notes []string
	if f.Meta != nil {
		if n := len(f.Meta.Xattrs); n > 0 {
			names := make([]string, 0, n)
			for _, x := range f.Meta.Xattrs {
				names = append(names, x.Name)
			}
			notes = append(notes, "extended attributes "+strings.Join(names, " "))
		}
		if !f.Meta.ACL.IsEmpty() {
			notes = append(notes, "POSIX ACL")
		}
		if f.Meta.Flags != 0 {
			notes = append(notes, fmt.Sprintf("attributes %#x", f.Meta.Flags))
		}
		if f.Meta.FCaps != nil {
			notes = append(notes, "file capabilities")
		}
		if f.Meta.HasProjID {
			notes = append(notes, fmt.Sprintf("project id %d", f.Meta.ProjID))
		}
		o := f.MetaOpts
		notes = append(notes, fmt.Sprintf("applying xattrs %v, attributes %v, ACLs %v", o.Xattrs, o.Attributes, o.Xattrs && !o.NoACLs))
	}
	for _, flag := range []struct {
		on   bool
		what string
	}{
		{f.KeepACLMode, "kept in Synology ACL mode"},
		{f.SynoClosed, "Synology ACL mode closed, the details pass gives its bits"},
		{f.KeepOwnTime, "its own time kept"},
		{f.Existed, "was already there"},
		{f.TimesOnly, "times only"},
		{f.Unlocked, fmt.Sprintf("opened to write into (mode before %04o)", f.PrevMode.Perm())},
		{f.FixedPerms, "archive records no permissions"},
	} {
		if flag.on {
			notes = append(notes, flag.what)
		}
	}
	if f.Ext != nil {
		if f.Ext.EFS != "" {
			notes = append(notes, "EFS "+f.Ext.EFS+" "+f.Ext.EFSNote)
		}
		if f.Ext.DirNote != "" {
			notes = append(notes, f.Ext.DirNote)
		}
		for _, n := range f.Ext.MetaNotes {
			notes = append(notes, "not applied: "+n)
		}
	}
	if len(notes) > 0 {
		b.WriteString("; " + strings.Join(notes, "; "))
	}
	return b.String()
}
