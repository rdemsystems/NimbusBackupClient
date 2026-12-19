//go:build darwin

package main

import (
	"os"
	"path/filepath"
)

// mountPlaces lists the volumes in /Volumes (other disks, network shares)
// for the folder browser beside "/".
func mountPlaces() []string {
	items, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil
	}
	var out []string
	for _, it := range items {
		if it.Name() != "" && it.Name()[0] != '.' {
			out = append(out, filepath.Join("/Volumes", it.Name()))
		}
	}
	return out
}
