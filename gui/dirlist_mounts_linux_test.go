//go:build linux

package main

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// The folder browser's places on Linux: disks, shares and a container's
// volumes, not the kernel's own file systems or what is under /proc, /sys,
// /dev, /run (removable media under /run/media are kept) or /boot.
func TestMountPlaces(t *testing.T) {
	text := `overlay / overlay rw,relatime 0 0
proc /proc proc rw,nosuid 0 0
tmpfs /dev tmpfs rw 0 0
sysfs /sys sysfs ro 0 0
cgroup /sys/fs/cgroup cgroup2 ro 0 0
/dev/sda1 /data ext4 rw,relatime 0 0
/dev/sda1 /etc/hosts ext4 rw,relatime 0 0
//nas/share /mnt/nas\040share cifs rw 0 0
/dev/sdb1 /run/media/mick/USB vfat rw 0 0
tmpfs /run/user/1000 tmpfs rw 0 0
/dev/sda2 /boot/efi vfat rw 0 0
/dev/sda3 /home xfs rw 0 0
/dev/sda3 /home xfs rw 0 0
/dev/loop0 /snap/core/1 squashfs ro 0 0
short line
`
	got := parseMountPlaces(text)
	want := []string{"/data", "/etc/hosts", "/home", "/mnt/nas share", "/run/media/mick/USB"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if u := unescapeMount(`a\134b\040`); u != `a\b ` {
		t.Errorf("unescape %q", u)
	}
	if u := unescapeMount(`a\04`); u != `a\04` {
		t.Errorf("short escape %q", u)
	}
}

// /proc/self/mountinfo: the same places, the kernel's network shares
// (cifs, smb3, nfs, nfs4) marked with what is mounted; a desktop share
// (gvfs) is not a place.
func TestMountInfoPlaces(t *testing.T) {
	text := `22 1 0:21 / / rw,relatime shared:1 - overlay overlay rw
23 22 0:5 / /proc rw,nosuid - proc proc rw
30 22 8:1 / /data rw,relatime shared:2 - ext4 /dev/sda1 rw
31 22 0:40 / /mnt/nas\040share rw,relatime shared:3 - cifs //nas/share rw,vers=3.1.1
32 22 0:41 / /mnt/nfs rw,relatime shared:4 master:1 - nfs4 nas:/export/data rw
33 22 0:42 / /mnt/smb rw - smb3 //nas/other rw
34 22 0:43 / /mnt/old rw - nfs nas:/old rw
35 22 0:44 / /run/user/1000/gvfs rw,nosuid - fuse.gvfsd-fuse gvfsd-fuse rw
36 22 0:45 / /srv/x rw -
short
`
	got := parseMountInfo(text)
	want := []mountPlace{
		{At: "/data", Source: "/dev/sda1"},
		{At: "/mnt/nas share", Network: true, Source: "//nas/share"},
		{At: "/mnt/nfs", Network: true, Source: "nas:/export/data"},
		{At: "/mnt/old", Network: true, Source: "nas:/old"},
		{At: "/mnt/smb", Network: true, Source: "//nas/other"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	// The signed-in account's desktop shares: a note, as root cannot enter
	// them; nothing for another account, or one not found.
	mounts := parseMountInfoLines(text)
	lookup := func(a string) (string, error) {
		if a == "mick" {
			return "1000", nil
		}
		if a == "eve" {
			return "1001", nil
		}
		return "", errors.New("unknown")
	}
	notes := gvfsNotes("mick", mounts, lookup)
	if len(notes) != 1 || notes[0].Path != "" || !strings.Contains(notes[0].Note, "mount the share for the system") {
		t.Errorf("mick: %+v", notes)
	}
	if n := gvfsNotes("eve", mounts, lookup); n != nil {
		t.Errorf("eve: %+v", n)
	}
	if n := gvfsNotes("nobody", mounts, lookup); n != nil {
		t.Errorf("nobody: %+v", n)
	}
	err := mountAccessError("/run/user/1000/gvfs/smb-share:server=nas,share=x", os.ErrPermission)
	if !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), "mount the share for the system") {
		t.Errorf("gvfs refusal: %v", err)
	}
	if err := mountAccessError("/srv/x", os.ErrPermission); err != os.ErrPermission {
		t.Errorf("other refusal: %v", err)
	}
}
