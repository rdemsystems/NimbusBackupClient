//go:build !windows

package main

// Windows file attributes have no meaning here.
func clearReadOnly(path string) {}
