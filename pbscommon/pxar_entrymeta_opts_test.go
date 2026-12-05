package pbscommon

import "testing"

// The restore options' -ignore-xattrs and -ignore-acls leave out only their
// own part of the archive's records.
func TestEntryMetaOptionsNarrow(t *testing.T) {
	defer func(x func(string, []Xattr) []string, s func(string, *EntryMeta, EntryMetaOptions) []string) {
		applyXattrsOS, applySecurityOS = x, s
	}(applyXattrsOS, applySecurityOS)
	xattrCalls, secCalls := 0, 0
	applyXattrsOS = func(string, []Xattr) []string { xattrCalls++; return nil }
	applySecurityOS = func(string, *EntryMeta, EntryMetaOptions) []string { secCalls++; return nil }

	withACL := &EntryMeta{Xattrs: []Xattr{{Name: "user.a", Value: []byte("1")}}, ACL: PosixACL{Users: []ACLEntry{{ID: 1000, Perm: 7}}}}
	withCaps := &EntryMeta{FCaps: []byte{1}}

	applyEntryXattrs("p", withACL, EntryMetaOptions{Xattrs: true, NoPlainXattrs: true})
	applyEntrySecurity("p", withACL, EntryMetaOptions{Xattrs: true, NoACLs: true})
	if xattrCalls != 0 || secCalls != 0 {
		t.Fatalf("left out parts applied: xattrs %d, security %d", xattrCalls, secCalls)
	}
	// File capabilities are not ACLs: kept with -ignore-acls.
	applyEntrySecurity("p", withCaps, EntryMetaOptions{Xattrs: true, NoACLs: true})
	applyEntryXattrs("p", withACL, EntryMetaOptions{Xattrs: true, NoACLs: true})
	applyEntrySecurity("p", withACL, EntryMetaOptions{Xattrs: true, NoPlainXattrs: true})
	if xattrCalls != 1 || secCalls != 2 {
		t.Fatalf("kept parts not applied: xattrs %d, security %d", xattrCalls, secCalls)
	}
	if !(EntryMetaOptions{Xattrs: true}).acls() || (EntryMetaOptions{Xattrs: true, NoACLs: true}).acls() || (EntryMetaOptions{}).acls() {
		t.Fatal("acls()")
	}
}
