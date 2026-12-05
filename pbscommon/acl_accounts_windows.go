package pbscommon

import "golang.org/x/sys/windows"

// lookupSID: does Windows know this account here (a local account of this
// computer, or one of a domain it can reach)?
func lookupSID(s string) bool {
	sid, err := windows.StringToSid(s)
	if err != nil {
		return true // not a SID we can judge: do not count it
	}
	_, _, _, err = sid.LookupAccount("")
	return err == nil
}
