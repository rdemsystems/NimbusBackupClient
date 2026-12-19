//go:build linux

package main

import (
	"reflect"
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
