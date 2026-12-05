//go:build !windows && !linux && !darwin && !freebsd

package pbscommon

// rawMachineID: no machine identifier is read on this system; the restore's
// same-system check then compares computer names.
func rawMachineID() string { return "" }
