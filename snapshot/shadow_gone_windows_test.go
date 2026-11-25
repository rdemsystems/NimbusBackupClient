package snapshot

import (
	"errors"
	"testing"
)

// A delete that fails because Windows already removed the shadow (Windows 7
// does so for a non-persistent backup shadow) counts as done; any other
// failure does not.
func TestShadowAlreadyGone(t *testing.T) {
	gone := errors.New("VSS error: IVssBackupComponents.DeleteSnapshots: VSS_E_OBJECT_NOT_FOUND - The specified object was not found. (0x80042308)")
	if !shadowAlreadyGone(gone) {
		t.Error("VSS_E_OBJECT_NOT_FOUND not taken as already gone")
	}
	if !shadowAlreadyGone(errors.New("DeleteSnapshots: 0x80042308")) {
		t.Error("the bare HRESULT not taken as already gone")
	}
	if shadowAlreadyGone(errors.New("VSS error: VSS_E_BAD_STATE (0x80042301)")) {
		t.Error("another VSS error taken as already gone")
	}
}
