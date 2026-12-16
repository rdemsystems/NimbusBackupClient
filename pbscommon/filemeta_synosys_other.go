//go:build !linux

package pbscommon

import "errors"

// Synology volumes are only Linux's: elsewhere no volume counts as one with
// Synology ACLs.

type noSynoSys struct{}

func newSynoSys() synoACLSys { return noSynoSys{} }

var errNoSynoSys = errors.New("Synology ACLs are only handled on Linux on x86_64")

func (noSynoSys) mountState(string) (synoState, string) { return synoNone, "" }

func (noSynoSys) archiveBits(string, bool) (uint32, error) { return 0, errNoSynoSys }

func (noSynoSys) setArchiveBits(string, bool, uint32) error { return errNoSynoSys }

func (noSynoSys) setACL(string, []byte) error { return errNoSynoSys }
