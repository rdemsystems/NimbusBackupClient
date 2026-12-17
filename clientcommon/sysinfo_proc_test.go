//go:build !windows && !darwin

package clientcommon

import "testing"

func TestMountOf(t *testing.T) {
	mounts := []string{
		"/dev/sda1 / ext4 rw,relatime 0 0",
		"//nas/share /mnt/nas cifs rw,username=someone 0 0",
		"/dev/md2 /volume1 btrfs rw 0 0",
		"tmpfs /volume1/tmp tmpfs rw 0 0",
		"/dev/sdb1 /mnt/my\\040disk xfs rw 0 0",
	}
	for path, want := range map[string]string{
		"/home/user":         "ext4 /",
		"/mnt/nas/docs":      "cifs /mnt/nas",
		"/volume1/photos":    "btrfs /volume1",
		"/volume1/tmp/x":     "tmpfs /volume1/tmp",
		"/volume10":          "ext4 /",
		"/mnt/my disk/files": "xfs /mnt/my disk",
	} {
		ty, mp := mountOf(mounts, path)
		if ty+" "+mp != want {
			t.Errorf("%s: %s %s, want %s", path, ty, mp, want)
		}
	}
}
