//go:build linux

package main

import (
	"os"
	"sort"
	"strconv"
	"strings"
)

// mountPlaces lists the mounted file systems the folder browser offers
// beside "/": disks, network shares and a container's volumes, from
// /proc/self/mounts.
func mountPlaces() []string {
	data, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	return parseMountPlaces(string(data))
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
