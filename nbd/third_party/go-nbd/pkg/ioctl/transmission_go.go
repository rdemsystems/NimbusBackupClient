//go:build linux && !cgo && (amd64 || 386 || arm || arm64 || riscv64)

package ioctl

// Salvanza: was transmission_go_amd64.go (linux && !cgo && amd64); the same
// on the architectures listed above, see negotiation_go.go.

const (
	TRANSMISSION_IOCTL_DISCONNECT = 43784
	TRANSMISSION_IOCTL_CLEAR_SOCK = 43780
	TRANSMISSION_IOCTL_CLEAR_QUE  = 43781
)
