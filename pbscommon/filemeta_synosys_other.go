//go:build !(linux && amd64)

package pbscommon

import "errors"

// Synology ACLs are only read and put back on Linux on x86_64, where
// Synology's system calls are known (filemeta_synosys_linux_amd64.go).
// Elsewhere no volume counts as one with Synology ACLs.

type noSynoSys struct{}

func newSynoSys() synoACLSys { return noSynoSys{} }

var errNoSynoSys = errors.New("Synology ACLs are only handled on Linux on x86_64")

func (noSynoSys) aclMount(string) bool { return false }

func (noSynoSys) archiveBits(string, bool) (uint32, error) { return 0, errNoSynoSys }

func (noSynoSys) setArchiveBits(string, bool, uint32) error { return errNoSynoSys }

func (noSynoSys) setACL(string, []byte) error { return errNoSynoSys }
