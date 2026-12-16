//go:build linux && !amd64

package pbscommon

import "errors"

// Linux on a processor other than x86_64 (DSM on ARM): Synology's system
// calls are numbered otherwise there and are not known, so none is made, but
// a volume with Synology ACLs is still recognised from mountinfo, for the
// restore's summary line and the backup's note.

type otherCPUSynoSys struct{ mounts synoMounts }

func newSynoSys() synoACLSys { return &otherCPUSynoSys{} }

var errNoSynoSys = errors.New("Synology permissions are not supported on this processor type yet (only x86_64)")

func (s *otherCPUSynoSys) mountState(path string) (synoState, string) {
	point, acl := s.mounts.find(path)
	if acl {
		return synoOtherCPU, point
	}
	return synoNone, point
}

func (*otherCPUSynoSys) archiveBits(string, bool) (uint32, error) { return 0, errNoSynoSys }

func (*otherCPUSynoSys) setArchiveBits(string, bool, uint32) error { return errNoSynoSys }

func (*otherCPUSynoSys) setACL(string, []byte) error { return errNoSynoSys }
