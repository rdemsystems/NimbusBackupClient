package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pbscommon"
)

// serviceKeyFileCheck refuses, in the service (pbscommon.RefuseKeyFileLinks),
// a key file that is a symbolic link or a junction, and one inside the
// service's own folder reached through a folder there that is one. Nothing is
// followed: each name is looked at with Lstat. The app takes a key file as
// it is (see RefuseKeyFileLinks for why).
func serviceKeyFileCheck(path string) error {
	if !pbscommon.KeyFileLinksRefused() || strings.TrimSpace(path) == "" {
		return nil
	}
	if dir, err := getConfigDir(); err == nil && pathWithin(path, dir) && !samePath(path, dir) {
		root := filepath.Clean(dir)
		rel, err := filepath.Rel(root, filepath.Clean(path))
		if err == nil {
			cur := root
			parts := strings.Split(rel, string(filepath.Separator))
			for _, name := range parts[:len(parts)-1] {
				cur = filepath.Join(cur, name)
				if fi, err := os.Lstat(cur); err == nil && pbscommon.IsLinkEntry(cur, fi) {
					return fmt.Errorf("the key file %s is reached through %s, a symbolic link or junction: %w", path, cur, pbscommon.ErrKeyFileLink)
				}
			}
		}
	}
	return pbscommon.CheckKeyFileNotLink(path)
}

// readServiceKeyFile reads a key file (an encryption key, a master public
// key) after serviceKeyFileCheck; in the service without following a link at
// its last name (pbscommon.ReadKeyFile).
func readServiceKeyFile(path string) ([]byte, error) {
	if err := serviceKeyFileCheck(path); err != nil {
		return nil, err
	}
	return pbscommon.ReadKeyFile(path)
}

// loadServiceKeyConfig is pbscommon.LoadKeyConfig after serviceKeyFileCheck.
func loadServiceKeyConfig(path string) (*pbscommon.KeyConfig, error) {
	if err := serviceKeyFileCheck(path); err != nil {
		return nil, err
	}
	return pbscommon.LoadKeyConfig(path)
}
