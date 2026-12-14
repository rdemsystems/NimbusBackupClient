package main

import (
	"reflect"
	"testing"

	"pbscommon"
)

// Without choices a restore does what the older switches always said, so
// Undelete and Roll back are unchanged.
func TestRestoreChoicesLegacyUnchanged(t *testing.T) {
	o := RestoreOptions{RestoreACLs: true}
	if m := o.entryMetaOptions(); m != (pbscommon.EntryMetaOptions{Xattrs: true, Attributes: true}) {
		t.Errorf("entry meta %+v", m)
	}
	a := o.fileMetaApplyOptions(true)
	if !a.ACLs || !a.Xattrs || !a.Attrs || !a.Streams || !a.Created || a.KeepNewTimes {
		t.Errorf("apply %+v", a)
	}
	o = RestoreOptions{SkipStreams: true, KeepNewTimes: true}
	if m := o.entryMetaOptions(); m.Xattrs || m.Attributes {
		t.Errorf("entry meta off %+v", m)
	}
	a = o.fileMetaApplyOptions(false)
	if a.ACLs || a.Streams || !a.KeepNewTimes {
		t.Errorf("apply off %+v", a)
	}
	if o.restoreOwners() != restoreOwnershipEnabled() {
		t.Error("owners")
	}
}

// With choices each detail follows its own option, as salvanza-cli restore.
func TestRestoreChoicesInto(t *testing.T) {
	var o RestoreOptions
	restoreChoicesInto(&o, &pbscommon.RestoreChoices{IgnoreACLs: true, NoTimes: true,
		Overwrite: pbscommon.OverwriteKinds{Symlinks: true}})
	if o.Choices == nil || !o.RestoreACLs || o.SkipStreams || !o.KeepNewTimes || !o.Overwrite {
		t.Fatalf("switches %+v", o)
	}
	m := o.entryMetaOptions()
	if !m.Xattrs || !m.Attributes || !m.NoACLs || m.NoPlainXattrs {
		t.Errorf("entry meta %+v", m)
	}
	a := o.fileMetaApplyOptions(true)
	if a.ACLs || !a.Xattrs || !a.Attrs || !a.Streams || a.Created || !a.KeepNewTimes {
		t.Errorf("apply %+v", a)
	}
	o = RestoreOptions{}
	restoreChoicesInto(&o, &pbscommon.RestoreChoices{IgnoreACLs: true, IgnoreXattrs: true, IgnorePermissions: true, IgnoreOwnership: true})
	if o.RestoreACLs || !o.SkipStreams || o.Overwrite || o.restoreOwners() {
		t.Fatalf("all off %+v", o)
	}
	o = RestoreOptions{RestoreACLs: true}
	restoreChoicesInto(&o, nil)
	if o.Choices != nil || !o.RestoreACLs {
		t.Fatal("nil choices changed the options")
	}
}

func TestSnapshotTreePatternSelection(t *testing.T) {
	idx := buildSnapshotTreeIndex(snapshotCacheKey{}, []SnapshotEntry{
		{Path: "Docs", IsDir: true},
		{Path: "Docs/etc", IsDir: true},
		{Path: "Docs/etc/app.conf", Size: 3},
		{Path: "Docs/notes.txt", Size: 5},
		{Path: "Photos", IsDir: true},
		{Path: "Photos/a.jpg", Size: 7},
		{Path: "Photos/etc", IsDir: true},
		{Path: "Photos/etc/x.conf", Size: 1},
	})
	var list []string
	idx.eachEntry(func(p string, isDir bool) {
		if isDir {
			p += "/"
		}
		list = append(list, p)
	})
	if want := []string{"Docs/", "Docs/etc/", "Docs/etc/app.conf", "Docs/notes.txt", "Photos/", "Photos/a.jpg", "Photos/etc/", "Photos/etc/x.conf"}; !reflect.DeepEqual(list, want) {
		t.Fatalf("order %q, want %q", list, want)
	}
	got := pbscommon.SelectInArchives(idx.eachEntry, []string{"*.conf"})
	if want := []string{"Docs/etc/app.conf", "Photos/etc/x.conf"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	got = pbscommon.SelectInArchives(idx.eachEntry, []string{"**", "!*.jpg"})
	if want := []string{"Docs/etc", "Docs/notes.txt", "Photos/etc"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
