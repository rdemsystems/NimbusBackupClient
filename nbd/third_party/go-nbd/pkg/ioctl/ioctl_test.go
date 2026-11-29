//go:build linux && !cgo && (amd64 || 386 || arm || arm64 || riscv64)

package ioctl

import "testing"

// The constants must be _IO(0xab, n) from linux/nbd.h, with the generic
// encoding: direction 0 and size 0, so just (0xab << 8) | n.
func TestNBDIoctlNumbers(t *testing.T) {
	io := func(nr uint) uint { return 0xab<<8 | nr }
	for _, c := range []struct {
		name string
		got  uint
		nr   uint
	}{
		{"NBD_SET_SOCK", NEGOTIATION_IOCTL_SET_SOCK, 0},
		{"NBD_SET_BLKSIZE", NEGOTIATION_IOCTL_SET_BLOCKSIZE, 1},
		{"NBD_DO_IT", NEGOTIATION_IOCTL_DO_IT, 3},
		{"NBD_CLEAR_SOCK", TRANSMISSION_IOCTL_CLEAR_SOCK, 4},
		{"NBD_CLEAR_QUE", TRANSMISSION_IOCTL_CLEAR_QUE, 5},
		{"NBD_SET_SIZE_BLOCKS", NEGOTIATION_IOCTL_SET_SIZE_BLOCKS, 7},
		{"NBD_DISCONNECT", TRANSMISSION_IOCTL_DISCONNECT, 8},
		{"NBD_SET_TIMEOUT", NEGOTIATION_IOCTL_SET_TIMEOUT, 9},
	} {
		if want := io(c.nr); c.got != want {
			t.Errorf("%s = %d, want %d", c.name, c.got, want)
		}
	}
}
