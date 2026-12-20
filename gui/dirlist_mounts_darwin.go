//go:build darwin

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// mountPlaces lists the volumes in /Volumes (other disks, network shares)
// for the folder browser beside "/"; a network share is marked.
func mountPlaces() []mountPlace {
	items, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil
	}
	var out []mountPlace
	for _, it := range items {
		if it.Name() == "" || it.Name()[0] == '.' {
			continue
		}
		p := filepath.Join("/Volumes", it.Name())
		m := mountPlace{At: p}
		var st syscall.Statfs_t
		if syscall.Statfs(p, &st) == nil {
			if t := fsTypeName(st.Fstypename[:]); macNetworkTypes[t] {
				m.Network, m.Source = true, fsTypeName(st.Mntfromname[:])
			}
		}
		out = append(out, m)
	}
	return out
}

// macNetworkTypes are macOS's network file systems.
var macNetworkTypes = map[string]bool{"smbfs": true, "nfs": true, "afpfs": true, "webdav": true}

func fsTypeName(b []int8) string {
	var s strings.Builder
	for _, c := range b {
		if c == 0 {
			break
		}
		s.WriteByte(byte(c))
	}
	return s.String()
}

// accountShareNotes: shares a user mounts on a Mac are listed in /Volumes.
func accountShareNotes(account string) []DirEntry { return nil }

// mountAccessError explains a refusal in a share a user mounted in /Volumes:
// macOS may keep root (the service) out of it.
func mountAccessError(path string, err error) error {
	if err != nil && strings.HasPrefix(path, "/Volumes/") && (errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EPERM)) {
		return fmt.Errorf("%s refuses the service: a network share mounted by a user can be closed to root; "+
			"mount it for the system (with automount or mount_smbfs as root), then it can be used: %w", path, err)
	}
	return err
}
