# go-nbd v0.3.2 (local copy)

A copy of [github.com/pojntfx/go-nbd](https://github.com/pojntfx/go-nbd) v0.3.2
(Apache License 2.0, see `LICENSE`), used by `nbd/go.mod` through a `replace`
line. Only `LICENSE`, `go.mod`, `go.sum` and `pkg/` are kept.

Changed from v0.3.2, so that `pbsnbd` builds for 32-bit Linux (the i686
recovery ISO):

- `pkg/ioctl/negotiation_go_amd64.go` and `transmission_go_amd64.go` became
  `negotiation_go.go` and `transmission_go.go`, built for amd64, 386, arm,
  arm64 and riscv64 instead of amd64 only. The values are unchanged: they are
  `_IO(0xab, n)` numbers, the same on every architecture with the generic
  ioctl encoding.
- `pkg/ioctl/ioctl_test.go` checks them against `linux/nbd.h`.

No release of go-nbd after v0.3.2 (October 2023) builds for 32-bit Linux. When
one does, drop this folder and the `replace` line.
