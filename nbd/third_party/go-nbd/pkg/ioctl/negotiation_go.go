//go:build linux && !cgo && (amd64 || 386 || arm || arm64 || riscv64)

package ioctl

// See /usr/include/linux/nbd.h
//
// Salvanza: was negotiation_go_amd64.go (linux && !cgo && amd64). These are
// _IO(0xab, n) numbers, which carry no argument size, so they are the same on
// every architecture with the generic ioctl encoding (_IOC_NONE = 0), and the
// file now builds for those (386 for the 32-bit recovery ISO). PowerPC, MIPS
// and SPARC encode _IO differently and are left out.

const (
	NEGOTIATION_IOCTL_SET_SOCK        = 43776
	NEGOTIATION_IOCTL_SET_BLOCKSIZE   = 43777
	NEGOTIATION_IOCTL_SET_SIZE_BLOCKS = 43783
	NEGOTIATION_IOCTL_DO_IT           = 43779
	NEGOTIATION_IOCTL_SET_TIMEOUT     = 43785
)
