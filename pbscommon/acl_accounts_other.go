//go:build !windows

package pbscommon

// lookupSID is nil off Windows: a Windows backup's permissions are not put
// back there, so its SIDs are not checked.
var lookupSID func(string) bool
