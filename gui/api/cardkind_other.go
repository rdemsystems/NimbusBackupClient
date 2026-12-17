//go:build !windows

package api

// cardDescriptions are the network adapters' descriptions by index: only
// Windows has them apart from the name.
func cardDescriptions() map[int]string { return nil }
