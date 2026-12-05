package main

import (
	"testing"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

// Each restore choice decides its own detail of an NTFS file from a disk
// image: unticking ACLs no longer leaves the permissions on because the
// attributes or streams are still ticked.
func TestImageMetaChoices(t *testing.T) {
	all := imagefs.AllMeta()
	for _, tc := range []struct {
		name    string
		choices pbscommon.RestoreChoices
		want    imagefs.MetaChoices
	}{
		{"everything", pbscommon.RestoreChoices{}, all},
		{"ACLs off", pbscommon.RestoreChoices{IgnoreACLs: true}, imagefs.MetaChoices{ACLs: false, Owners: true, Streams: true, EAs: true, Attrs: true, Times: true}},
		{"owners off", pbscommon.RestoreChoices{IgnoreOwnership: true}, imagefs.MetaChoices{ACLs: true, Owners: false, Streams: true, EAs: true, Attrs: true, Times: true}},
		{"streams off", pbscommon.RestoreChoices{IgnoreXattrs: true}, imagefs.MetaChoices{ACLs: true, Owners: true, Streams: false, EAs: false, Attrs: true, Times: true}},
		{"attributes off", pbscommon.RestoreChoices{IgnorePermissions: true}, imagefs.MetaChoices{ACLs: true, Owners: true, Streams: true, EAs: true, Attrs: false, Times: true}},
		{"times off", pbscommon.RestoreChoices{NoTimes: true}, imagefs.MetaChoices{ACLs: true, Owners: true, Streams: true, EAs: true, Attrs: true, Times: false}},
		{"all off", pbscommon.RestoreChoices{IgnoreACLs: true, IgnoreXattrs: true, IgnoreOwnership: true, IgnorePermissions: true, NoTimes: true}, imagefs.MetaChoices{}},
	} {
		var o RestoreOptions
		ch := tc.choices
		restoreChoicesInto(&o, &ch)
		if got := o.imageMetaChoices(); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}

	// Without choices (older callers): permissions, owners and attributes
	// follow RestoreACLs, streams follow SkipStreams, times follow KeepNewTimes.
	if got := (RestoreOptions{}).imageMetaChoices(); got != (imagefs.MetaChoices{Streams: true, EAs: true, Times: true}) {
		t.Errorf("no choices, no ACLs: %+v", got)
	}
	if got := (RestoreOptions{RestoreACLs: true, SkipStreams: true, KeepNewTimes: true}).imageMetaChoices(); got != (imagefs.MetaChoices{ACLs: true, Owners: true, Attrs: true}) {
		t.Errorf("no choices, ACLs: %+v", got)
	}
}
