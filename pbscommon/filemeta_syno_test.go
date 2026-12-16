package pbscommon

import (
	"encoding/json"
	"testing"
)

// Lines as /proc/self/mountinfo has them on a Synology DSM 7.2 host and in a
// container there with a shared folder bind-mounted, and on a plain Linux.
const synoMountInfo = `21 1 0:20 / / rw,relatime - rootfs rootfs rw
45 21 0:37 / /volume1 rw,relatime shared:30 - btrfs /dev/mapper/cachedev_0 rw,synoacl,space_cache=v2,auto_reclaim_space,metadata_ratio=50,syno_allocator,subvolid=256,subvol=/@syno
46 21 0:38 / /volume2 rw,relatime shared:31 - btrfs /dev/mapper/cachedev_1 rw,space_cache=v2,subvolid=256,subvol=/@syno
300 290 0:37 /@syno/data/rdrestore /restore rw,relatime - btrfs /dev/mapper/cachedev_0 rw,synoacl,space_cache=v2
301 290 0:37 /@syno/data/my\040share /mnt/my\040share rw,relatime - btrfs /dev/mapper/cachedev_0 rw,synoacl
302 290 0:51 / /restore/tmp rw,nosuid - tmpfs tmpfs rw
303 290 0:52 / /opt rw,synoacl - ext4 /dev/sdb1 rw
`

func TestParseMountInfoSynoACL(t *testing.T) {
	m := parseMountInfo(synoMountInfo)
	if len(m) != 7 {
		t.Fatalf("%d mounts, want 7: %+v", len(m), m)
	}
	if !anySynoACL(m) || anySynoACL(parseMountInfo("21 1 0:20 / / rw - ext4 /dev/sda1 rw\n")) {
		t.Fatal("anySynoACL wrong")
	}
	for _, c := range []struct {
		path string
		want bool
	}{
		{"/volume1/data/rdtest/plain.txt", true},
		{"/volume1", true},
		{"/volume10/x", false}, // not inside /volume1
		{"/volume2/data/x", false},
		{"/restore/out/sub/deep", true},
		{"/restore/tmp/x", false}, // a tmpfs mounted on top, inside
		{"/mnt/my share/a b.txt", true},
		{"/mnt/my", false},
		{"/opt/x", true}, // the option among the mount's own options
		{"/home/user", false},
		{"/", false},
	} {
		if got := onSynoACLMount(m, c.path); got != c.want {
			t.Errorf("%s: %v, want %v", c.path, got, c.want)
		}
	}
	// The later of two mounts at the same place is the one on top.
	two := parseMountInfo("1 0 0:1 / /data rw - btrfs /dev/a rw,synoacl\n2 0 0:2 / /data rw - ext4 /dev/b rw\n")
	if onSynoACLMount(two, "/data/x") {
		t.Error("the mount on top is not used")
	}
}

// SynoBits travels as "sy" and is left out when 0, so the details of
// anything but a Synology volume are as before, and a reader without the
// field (an older version) reads the rest as before.
func TestSynoBitsJSON(t *testing.T) {
	b, _ := json.Marshal(FileMetaEntry{Path: "a", SynoBits: 0x353})
	if string(b) != `{"p":"a","s":0,"a":0,"sy":851}` {
		t.Errorf("got %s", b)
	}
	b, _ = json.Marshal(FileMetaEntry{Path: "a"})
	if string(b) != `{"p":"a","s":0,"a":0}` {
		t.Errorf("got %s", b)
	}
	var old struct {
		Path string `json:"p"`
	}
	if err := json.Unmarshal([]byte(`{"p":"a","s":0,"a":0,"sy":851}`), &old); err != nil || old.Path != "a" {
		t.Errorf("an older reader: %v %+v", err, old)
	}
}

func TestSynoSnapshot(t *testing.T) {
	plain := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "."}, {Path: "a", Xattrs: map[string][]byte{"user.x": {1}}}}}
	if SynoSnapshot(plain) || SynoSnapshot(nil) {
		t.Error("a plain backup taken for a Synology one")
	}
	bits := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "."}, {Path: "a", SynoBits: 0x253}}}
	old := &BackupFileMeta{Entries: []FileMetaEntry{{Path: "."}, {Path: "a", Xattrs: map[string][]byte{SynoACLXattr: {1}}}}}
	if !SynoSnapshot(bits) || !SynoSnapshot(old) {
		t.Error("a Synology backup not recognised")
	}
}

func TestSynoWanted(t *testing.T) {
	acl := map[string][]byte{SynoACLXattr: []byte("acl")}
	for _, c := range []struct {
		name string
		e    FileMetaEntry
		mode uint32
		want uint32
	}{
		{"own ACL", FileMetaEntry{SynoBits: 0x353, Xattrs: acl}, 0o100000, 0x353},
		{"inherits only", FileMetaEntry{SynoBits: 0x253}, 0o100000, 0x253},
		{"has_ACL without the ACL", FileMetaEntry{SynoBits: 0x353}, 0o100000, 0x253},
		{"Linux mode", FileMetaEntry{SynoBits: 0x13}, 0o100644, 0},
		{"older backup, own ACL", FileMetaEntry{Xattrs: acl}, 0o40000, synoOldOwnACL},
		{"older backup, inherits only", FileMetaEntry{}, 0o100000, 0},
		{"older backup, ACL but a mode", FileMetaEntry{Xattrs: acl}, 0o100644, 0},
	} {
		got, _, _ := synoWanted(FileMetaItem{Entry: c.e, File: PXARExtractedFile{RawMode: c.mode}})
		if got != c.want {
			t.Errorf("%s: %#x, want %#x", c.name, got, c.want)
		}
	}
}
