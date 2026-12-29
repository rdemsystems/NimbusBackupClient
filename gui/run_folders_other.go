//go:build !windows

package main

import (
	"os"
	"os/user"
	"strconv"
	"strings"
)

// runFolderPlaces are the system's folders on Linux (and the other systems
// that are not Windows): /etc, /usr, /bin, /sbin, /lib*, /boot, /var, /opt,
// the homes (where only who's own home is not a system folder, and /root
// is root's), and the mount points: "/" and the top folder of every other
// mounted file system (a separate /home or /data) are a drive's root.
func runFolderPlaces(who actor) systemPlaces {
	return systemPlaces{
		system:     []string{"/etc", "/usr", "/bin", "/sbin", "/boot", "/var", "/opt"},
		libTop:     true,
		homes:      []string{homesDirectory},
		single:     []string{"/root"},
		own:        ownHomeOf(who),
		volumeRoot: rollbackVolumeRoot,
	}
}

// runFolderMountedVolume: only Windows mounts volumes at reparse points.
func runFolderMountedVolume(string) bool { return false }

// runFolderLongPath is clean as it is: only Windows has short names.
func runFolderLongPath(clean string) (string, error) { return clean, nil }

// ownAccountHome is the home folder the system has for the account this
// process runs as, by its user number (the passwd entry, not $HOME), ""
// when it has none.
func ownAccountHome() string {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil || u.HomeDir == "" {
		return ""
	}
	return u.HomeDir
}

// accountHome is the home folder the system has for the web page's account
// ("" when it has none).
func accountHome(account, _ string) string {
	name := accountUserPart(account)
	if name == "" {
		return ""
	}
	u, err := user.Lookup(name)
	if err != nil || u.HomeDir == "" {
		return ""
	}
	return u.HomeDir
}

// accountUserPart is the user name of an account written DOMAIN\name or
// name@domain.
func accountUserPart(account string) string {
	a := strings.TrimSpace(account)
	if i := strings.LastIndexAny(a, `\/`); i >= 0 {
		a = a[i+1:]
	}
	if i := strings.IndexByte(a, '@'); i >= 0 {
		a = a[:i]
	}
	return a
}
