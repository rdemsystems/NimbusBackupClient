package pbscommon

import "golang.org/x/sys/unix"

func rawMachineID() string {
	v, err := unix.Sysctl("kern.hostuuid")
	if err != nil {
		return ""
	}
	return v
}
