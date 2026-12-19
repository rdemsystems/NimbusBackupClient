//go:build !linux && !darwin

package main

// mountPlaces: on Windows the drives (listRoots) are the places already.
func mountPlaces() []string { return nil }
