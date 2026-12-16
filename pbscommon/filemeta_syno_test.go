package pbscommon

import (
	"encoding/json"
	"os"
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
		path  string
		want  bool
		point string
	}{
		{"/volume1/data/rdtest/plain.txt", true, "/volume1"},
		{"/volume1", true, "/volume1"},
		{"/volume10/x", false, "/"}, // not inside /volume1
		{"/volume2/data/x", false, "/volume2"},
		{"/restore/out/sub/deep", true, "/restore"},
		{"/restore/tmp/x", false, "/restore/tmp"}, // a tmpfs mounted on top, inside
		{"/mnt/my share/a b.txt", true, "/mnt/my share"},
		{"/mnt/my", false, "/"},
		{"/opt/x", true, "/opt"}, // the option among the mount's own options
		{"/home/user", false, "/"},
		{"/", false, "/"},
	} {
		if point, got := synoMountOf(m, c.path); got != c.want || point != c.point {
			t.Errorf("%s: %v on %s, want %v on %s", c.path, got, point, c.want, c.point)
		}
	}
	// The later of two mounts at the same place is the one on top.
	two := parseMountInfo("1 0 0:1 / /data rw - btrfs /dev/a rw,synoacl\n2 0 0:2 / /data rw - ext4 /dev/b rw\n")
	if _, acl := synoMountOf(two, "/data/x"); acl {
		t.Error("the mount on top is not used")
	}
}

// The first SYNOFStat on a volume is trusted only when its answer looks like
// archive bits.
func TestSynoProbeSane(t *testing.T) {
	for _, c := range []struct {
		bits uint32
		mode os.FileMode
		want bool
	}{
		// ACL mode, which shows 000; Linux mode; ACL mode but a mode
		{0x253, os.ModeDir, true},
		{0x13, os.ModeDir | 0o755, true},
		{0x253, os.ModeDir | 0o755, false},
		{0, os.ModeDir, false},
		{0x10253, os.ModeDir, false},
		{0xdeadbeef, os.ModeDir | 0o755, false},
	} {
		if got := synoProbeSane(c.bits, c.mode); got != c.want {
			t.Errorf("%#x %v: %v, want %v", c.bits, c.mode, got, c.want)
		}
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
	recorded := &synoRecorded{meta: &BackupFileMeta{Entries: []FileMetaEntry{{Path: ".", SynoBits: 0x253}}}}
	for _, c := range []struct {
		name     string
		e        FileMetaEntry
		mode     uint32
		rec      *synoRecorded
		want     uint32
		writeACL bool
		missing  bool
	}{
		{"own ACL", FileMetaEntry{SynoBits: 0x353, Xattrs: acl}, 0o100000, recorded, 0x353, true, false},
		{"inherits only", FileMetaEntry{SynoBits: 0x253}, 0o100000, recorded, 0x253, false, false},
		{"has_ACL without the ACL", FileMetaEntry{SynoBits: 0x353}, 0o100000, recorded, synoNewEntry, false, true},
		{"inheritance off without the ACL", FileMetaEntry{SynoBits: 0x313}, 0o40000, recorded, synoNewEntry, false, true},
		{"Linux mode", FileMetaEntry{SynoBits: 0x13}, 0o100644, recorded, 0, false, false},
		{"bits not read, own ACL", FileMetaEntry{Xattrs: acl}, 0o100000, recorded, 0, false, true},
		{"bits not read, no ACL", FileMetaEntry{}, 0o100000, recorded, 0, false, false},
		{"older backup, own ACL", FileMetaEntry{Xattrs: acl}, 0o40000, nil, synoOldOwnACL, true, false},
		{"older backup, inherits only", FileMetaEntry{}, 0o100000, nil, 0, false, false},
		{"older backup, ACL but a mode", FileMetaEntry{Xattrs: acl}, 0o100644, nil, 0, false, false},
	} {
		p := synoWanted(FileMetaItem{Entry: c.e, File: PXARExtractedFile{RawMode: c.mode}, synoRec: c.rec})
		if p.bits != c.want || p.writeACL != c.writeACL || (p.missing != "") != c.missing {
			t.Errorf("%s: %+v, want bits %#x, ACL %v, reported %v", c.name, p, c.want, c.writeACL, c.missing)
		}
	}
}
