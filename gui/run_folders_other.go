//go:build !windows

package main

import "os/user"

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
