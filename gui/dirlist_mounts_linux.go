//go:build linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"sort"
	"strconv"
	"strings"
)

// mountPlaces lists the mounted file systems the folder browser offers
// beside "/": disks, network shares (marked, with what is mounted) and a
// container's volumes, from /proc/self/mountinfo (or /proc/self/mounts).
func mountPlaces() []mountPlace {
	if data, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		return parseMountInfo(string(data))
	}
	data, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	var out []mountPlace
	for _, p := range parseMountPlaces(string(data)) {
		out = append(out, mountPlace{At: p})
	}
	return out
}

// mountNetworkTypes are the kernel's network file systems: a share mounted
// for the system, which the service can use like any folder.
var mountNetworkTypes = map[string]bool{
	"cifs": true, "smb3": true, "smbfs": true, "nfs": true, "nfs4": true,
}

// mountEntry is one line of /proc/self/mountinfo: where, the type and what
// is mounted.
type mountEntry struct{ At, FSType, Source string }

// parseMountInfoLines reads a /proc/self/mountinfo text ("36 35 98:0 /
// /mnt rw master:1 - ext4 /dev/sda1 rw": the mount point is the 5th field,
// the type and source follow the "-").
func parseMountInfoLines(text string) []mountEntry {
	var out []mountEntry
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 7 {
			continue
		}
		dash := -1
		for i := 6; i < len(f); i++ {
			if f[i] == "-" {
				dash = i
				break
			}
		}
		if dash < 0 || dash+2 >= len(f) {
			continue
		}
		out = append(out, mountEntry{At: unescapeMount(f[4]), FSType: f[dash+1], Source: unescapeMount(f[dash+2])})
	}
	return out
}

// parseMountInfo is parseMountPlaces for a /proc/self/mountinfo text, with
// the network shares marked.
func parseMountInfo(text string) []mountPlace {
	var b strings.Builder
	byAt := map[string]mountEntry{}
	for _, e := range parseMountInfoLines(text) {
		// The same line in /proc/self/mounts form, so both are filtered alike.
		fmt.Fprintf(&b, "%s %s %s rw 0 0\n", strings.ReplaceAll(e.Source, " ", `\040`), strings.ReplaceAll(e.At, " ", `\040`), e.FSType)
		byAt[e.At] = e // the last mount at a place is the one seen there
	}
	var out []mountPlace
	for _, at := range parseMountPlaces(b.String()) {
		e := byAt[at]
		out = append(out, mountPlace{At: at, Network: mountNetworkTypes[e.FSType], Source: e.Source})
	}
	return out
}

// accountShareNotes: a desktop share (gvfs) of account, under
// /run/user/<uid>/gvfs, is a FUSE mount of that user's alone, which root (the
// service) cannot enter. The folder browser is told so, rather than offered
// a place that cannot be used.
func accountShareNotes(account string) []DirEntry {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	return gvfsNotes(account, parseMountInfoLines(string(data)), lookupUID)
}

func lookupUID(account string) (string, error) {
	u, err := user.Lookup(account)
	if err != nil {
		return "", err
	}
	return u.Uid, nil
}

// gvfsNotes is accountShareNotes over mounts, with lookup finding account's
// user number.
func gvfsNotes(account string, mounts []mountEntry, lookup func(string) (string, error)) []DirEntry {
	if account == "" {
		return nil
	}
	uid, err := lookup(account)
	if err != nil || uid == "" {
		return nil
	}
	at := "/run/user/" + uid + "/gvfs"
	for _, m := range mounts {
		if m.At == at && strings.HasPrefix(m.FSType, "fuse.gvfs") {
			return []DirEntry{{Name: gvfsNoteText(account), Note: gvfsNoteText(account)}}
		}
	}
	return nil
}

func gvfsNoteText(account string) string {
	return fmt.Sprintf("Network shares opened on the desktop of %s (gvfs) cannot be used by the service: "+
		"mount the share for the system (in /etc/fstab, as cifs or nfs), then it is listed here.", account)
}

// mountAccessError explains a refusal in a desktop share (gvfs) of a user.
func mountAccessError(path string, err error) error {
	if err != nil && strings.HasPrefix(path, "/run/user/") && strings.Contains(path, "/gvfs") &&
		(errors.Is(err, os.ErrPermission) || strings.Contains(err.Error(), "permission denied")) {
		return fmt.Errorf("%s is a network share opened on a user's desktop (gvfs), which the service cannot use; "+
			"mount the share for the system (in /etc/fstab, as cifs or nfs): %w", path, err)
	}
	return err
}

// mountSkipTypes are the kernel's own file systems and those that hold no
// files a restore would go to.
var mountSkipTypes = map[string]bool{
	"proc": true, "sysfs": true, "devpts": true, "devtmpfs": true, "tmpfs": true, "ramfs": true,
	"cgroup": true, "cgroup2": true, "mqueue": true, "securityfs": true, "pstore": true, "debugfs": true,
	"tracefs": true, "bpf": true, "configfs": true, "fusectl": true, "hugetlbfs": true, "autofs": true,
	"binfmt_misc": true, "nsfs": true, "efivarfs": true, "rpc_pipefs": true, "selinuxfs": true,
	"squashfs": true, "overlay": true, "fuse.gvfsd-fuse": true, "fuse.portal": true, "nfsd": true,
}

// mountSkipUnder are the places under which nothing is offered.
var mountSkipUnder = []string{"/proc", "/sys", "/dev", "/run", "/snap", "/boot", "/var/lib/docker", "/var/lib/containers"}

// parseMountPlaces reads the mount points of a /proc/self/mounts text,
// keeping those worth offering, sorted, without "/" (always offered).
func parseMountPlaces(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		at, fstype := unescapeMount(f[1]), f[2]
		if at == "/" || mountSkipTypes[fstype] || seen[at] || !strings.HasPrefix(at, "/") {
			continue
		}
		skip := false
		for _, s := range mountSkipUnder {
			if at == s || strings.HasPrefix(at, s+"/") {
				// Removable media mounted by the desktop are offered.
				skip = !strings.HasPrefix(at, "/run/media/")
				break
			}
		}
		if skip {
			continue
		}
		seen[at] = true
		out = append(out, at)
	}
	sort.Strings(out)
	return out
}

// unescapeMount undoes the kernel's octal escapes (\040 for a space).
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
