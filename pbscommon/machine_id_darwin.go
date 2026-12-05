package pbscommon

import "golang.org/x/sys/unix"

func rawMachineID() string {
	v, err := unix.Sysctl("kern.uuid")
	if err != nil {
		return ""
	}
	return v
}
