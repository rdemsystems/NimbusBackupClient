//go:build !windows
// +build !windows

package main

import "errors"

// listRoots returns the tree-picker's root nodes on non-Windows platforms:
// just "/" — this fork's GUI targets Windows, but the CLI/backend also
// builds for linux (see disklist_linux.go's equivalent split), so this stub
// keeps that build working rather than special-casing Windows everywhere
// ListDirectory is reachable.
func listRoots() ([]DirEntry, error) {
	return []DirEntry{{Name: "/", Path: "/", IsDir: true}}, nil
}

// accountSID and userNetworkDrives: mapped drives are Windows only.
func accountSID(account string) (string, error) {
	return "", errors.New("mapped drives are on Windows only")
}

func userNetworkDrives(sid string) (map[string]string, error) {
	return nil, errors.New("mapped drives are on Windows only")
}
