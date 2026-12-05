//go:build windows

package pbscommon

import (
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_WINMETA=1) setup of the folder the live test of the NTFS details
// backs up (gui TestWinMetaLive), on an NTFS drive, as the account the test
// will run as. PBS_META_SRC is the folder to make (it is removed first). Each
// element that this account or this drive cannot make is said in the log and
// left out; the live test then compares what exists.
//
// The folder holds: a file with a 50 MB and several 3 MB alternate data
// streams, a file and a folder with an audit entry (SACL), files with short
// names (made by Windows, and one set by hand), a case-sensitive folder with
// names that differ only in case, a file with an object ID, an encrypted
// folder, a pinned and an unpinned file, and files with an old last access time.
func TestWinMetaSetup(t *testing.T) {
	if os.Getenv("PBS_WINMETA") == "" {
		t.Skip("set PBS_WINMETA=1")
	}
	src := os.Getenv("PBS_META_SRC")
	if src == "" {
		t.Skip("set PBS_META_SRC")
	}
	if len(src) < 12 {
		t.Fatalf("refusing to clear %q", src)
	}
	clearTree(src)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	say := func(format string, a ...any) { t.Logf("setup: "+format, a...) }
	run := func(name string, args ...string) string {
		out, err := exec.Command(name, args...).CombinedOutput()
		if err != nil {
			say("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
		return strings.TrimSpace(string(out))
	}
	must(os.MkdirAll(src, 0o755))
	must(os.WriteFile(filepath.Join(src, "meta-marker.txt"), []byte("marker"), 0o644))
	// Short names are made for new files only while the volume creates them.
	say("8dot3name: %s", run("fsutil", "8dot3name", "query", filepath.VolumeName(src)))
	run("fsutil", "8dot3name", "set", filepath.VolumeName(src), "0")

	randomBytes := func(n int) []byte {
		b := make([]byte, n)
		_, _ = rand.Read(b)
		return b
	}

	// Streams: one of 50 MB, several of 3 MB, and small ones.
	streams := filepath.Join(src, "streams")
	must(os.MkdirAll(streams, 0o755))
	big := filepath.Join(streams, "big streams.dat")
	must(os.WriteFile(big, []byte("main content"), 0o644))
	must(os.WriteFile(big+":fifty", randomBytes(50<<20), 0o644))
	for i := 1; i <= 4; i++ {
		must(os.WriteFile(fmt.Sprintf("%s:three%d", big, i), randomBytes(3<<20), 0o644))
	}
	must(os.WriteFile(big+":Zone.Identifier", []byte("[ZoneTransfer]\r\nZoneId=3\r\n"), 0o644))
	must(os.WriteFile(big+":empty", nil, 0o644))
	must(os.MkdirAll(filepath.Join(streams, "folder"), 0o755))
	must(os.WriteFile(filepath.Join(streams, "folder")+":folderstream", randomBytes(2<<20), 0o644))
	// Past the 8 MiB the details file keeps in all: many small streams.
	many := filepath.Join(streams, "many")
	must(os.MkdirAll(many, 0o755))
	for i := 0; i < 12; i++ {
		f := filepath.Join(many, fmt.Sprintf("file%02d.bin", i))
		must(os.WriteFile(f, []byte{byte(i)}, 0o644))
		must(os.WriteFile(f+":payload", randomBytes(900<<10), 0o644))
	}

	// Audit entries (SACL): needs the Security privilege.
	audit := filepath.Join(src, "audit")
	must(os.MkdirAll(audit, 0o755))
	must(os.WriteFile(filepath.Join(audit, "audited.txt"), []byte("audited"), 0o644))
	if EnableSecurityPrivilege() {
		for _, p := range []string{filepath.Join(audit, "audited.txt"), audit} {
			sd, err := windows.SecurityDescriptorFromString("S:(AU;SAFA;FW;;;WD)(AU;FA;DT;;;BA)")
			must(err)
			sacl, _, err := sd.SACL()
			must(err)
			if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.SACL_SECURITY_INFORMATION, nil, nil, nil, sacl); err != nil {
				say("audit entry on %s: %v", p, err)
			}
		}
	} else {
		say("no Security privilege: no audit entries made")
	}

	// Short names.
	shorts := filepath.Join(src, "shortnames")
	must(os.MkdirAll(shorts, 0o755))
	for _, n := range []string{"A long file name one.txt", "Another long file name.doc", "UPPER and lower Mixed.Text"} {
		must(os.WriteFile(filepath.Join(shorts, n), []byte(n), 0o644))
	}
	must(os.MkdirAll(filepath.Join(shorts, "A long folder name"), 0o755))
	custom := filepath.Join(shorts, "custom short name.txt")
	must(os.WriteFile(custom, []byte("custom"), 0o644))
	if err := applyShortName(custom, "MYCUST~7.TXT"); err != nil {
		say("custom short name: %v", err)
	}

	// Case-sensitive folder.
	cs := filepath.Join(src, "casesensitive")
	must(os.MkdirAll(cs, 0o755))
	if err := setCaseSensitive(cs, true); err != nil {
		say("case-sensitive folder: %v", err)
	} else {
		must(os.WriteFile(filepath.Join(cs, "Name.txt"), []byte("upper"), 0o644))
		must(os.WriteFile(filepath.Join(cs, "name.txt"), []byte("lower"), 0o644))
		must(os.MkdirAll(filepath.Join(cs, "Sub"), 0o755))
		must(os.MkdirAll(filepath.Join(cs, "sub"), 0o755))
		must(os.WriteFile(filepath.Join(cs, "sub", "inner.txt"), []byte("inner"), 0o644))
	}

	// Object IDs.
	ids := filepath.Join(src, "objectids")
	must(os.MkdirAll(ids, 0o755))
	f1, f2 := filepath.Join(ids, "has id.txt"), filepath.Join(ids, "has custom id.txt")
	must(os.WriteFile(f1, []byte("id"), 0o644))
	must(os.WriteFile(f2, []byte("id2"), 0o644))
	say("fsutil objectid create: %s", run("fsutil", "objectid", "create", f1))
	if err := applyObjectID(f2, []byte{0xa1, 0xb2, 0xc3, 0xd4, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 0x77}); err != nil {
		say("custom object ID: %v", err)
	}
	must(os.WriteFile(filepath.Join(ids, "no id.txt"), []byte("none"), 0o644))

	// OneDrive style states.
	cloud := filepath.Join(src, "cloud")
	must(os.MkdirAll(cloud, 0o755))
	for _, n := range []string{"pinned.txt", "unpinned.txt", "plain.txt"} {
		must(os.WriteFile(filepath.Join(cloud, n), []byte(n), 0o644))
	}
	run("attrib", "+P", filepath.Join(cloud, "pinned.txt"))
	run("attrib", "+U", filepath.Join(cloud, "unpinned.txt"))
	run("attrib", "+H", "+R", filepath.Join(cloud, "plain.txt"))

	// Encrypted folder.
	enc := filepath.Join(src, "encrypted folder")
	must(os.MkdirAll(enc, 0o755))
	if out := run("cipher", "/e", enc); !strings.Contains(out, "[OK]") {
		say("encrypted folder: %s", out)
	} else {
		must(os.WriteFile(filepath.Join(enc, "inside.txt"), []byte("new files in it are encrypted"), 0o644))
	}

	// Last access time, creation time: fixed old values.
	times := filepath.Join(src, "times")
	must(os.MkdirAll(times, 0o755))
	for i, n := range []string{"old1.txt", "old2.txt"} {
		p := filepath.Join(times, n)
		must(os.WriteFile(p, []byte(n), 0o644))
		must(applyFileTimes(p, 131000000000000000+int64(i)*10000000, 132000000000000000+int64(i)*20000000))
	}
	say("done: %s", src)
}

func clearTree(root string) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			pp, e := windows.UTF16PtrFromString(p)
			if e == nil {
				_ = windows.SetFileAttributes(pp, windows.FILE_ATTRIBUTE_NORMAL)
			}
		}
		return nil
	})
	_ = os.RemoveAll(root)
}
