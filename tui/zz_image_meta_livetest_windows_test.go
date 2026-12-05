//go:build windows

package tui

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/imagefs"
	"pbscommon"
)

// Opt-in: the text window's disk image restore against the machine backup made
// by the app's TestLiveImageMeta (PBS_META_ID is its group, PBS_META_SRC the
// folder on the test volume it was made from, such as M:\meta; the PBS_LIVE_
// variables name the test PBS, as in gui/livetest_server_test.go; run
// elevated). Restores the folder once for each of the restore choices on and
// off and compares every file, folder and link with the source, element by
// element.
func TestLiveImageMeta(t *testing.T) {
	src, id := os.Getenv("PBS_META_SRC"), os.Getenv("PBS_META_ID")
	if src == "" || id == "" {
		t.Skip("set PBS_META_SRC, PBS_META_ID and the PBS_LIVE_ variables")
	}
	acc := Access{BaseURL: os.Getenv("PBS_LIVE_URL"), Fingerprint: os.Getenv("PBS_LIVE_FINGERPRINT"), Datastore: os.Getenv("PBS_LIVE_DATASTORE"),
		AuthID: os.Getenv("PBS_LIVE_AUTHID"), Secret: os.Getenv("PBS_LIVE_SECRET")}
	if acc.BaseURL == "" || acc.Secret == "" {
		t.Skip("set the PBS_LIVE_ variables")
	}
	snaps, err := listSnapshotsOf(acc, "host", id)
	if err != nil || len(snaps) == 0 {
		t.Fatalf("snapshots of %s: %v %v", id, snaps, err)
	}
	s := snaps[0]
	if !s.isImage() {
		t.Fatalf("%s is not a disk image snapshot: %+v", id, s)
	}
	cat, err := readImageCatalog(acc, s, "")
	if err != nil {
		t.Fatal(err)
	}
	vol := ""
	for _, c := range cat {
		if c.Dir && strings.HasSuffix(c.Path, "/meta") && strings.Count(c.Path, "/") == 1 {
			vol = strings.TrimSuffix(c.Path, "/meta")
		}
	}
	if vol == "" {
		t.Fatalf("no volume of snapshot %s has a folder named meta", id)
	}

	root := filepath.Join(`C:\pbstest\agent-win-image`, "out-tui")
	need := []string{"content", "link", "permissions (DACL)", "owner", "alternate data streams", "extended attributes", "attributes",
		"compression", "compression (on disk)", "sparse flag", "sparse holes", "modification time", "creation time", "efs file refused"}
	variants := []struct {
		name    string
		choices pbscommon.RestoreChoices
		picks   []string
	}{
		{name: "all on"},
		{name: "ACLs off", choices: pbscommon.RestoreChoices{IgnoreACLs: true}},
		{name: "owners off", choices: pbscommon.RestoreChoices{IgnoreOwnership: true}},
		{name: "streams and EAs off", choices: pbscommon.RestoreChoices{IgnoreXattrs: true}},
		{name: "attributes off", choices: pbscommon.RestoreChoices{IgnorePermissions: true}},
		{name: "times off", choices: pbscommon.RestoreChoices{NoTimes: true}},
		{name: "all off", choices: pbscommon.RestoreChoices{IgnoreACLs: true, IgnoreXattrs: true, IgnoreOwnership: true, IgnorePermissions: true, NoTimes: true}},
		{name: "picked files", picks: []string{"meta/acl/prot.txt", "meta/ads/withads.txt", "meta/sparse/sparse.bin", "meta/comp/compfile.txt", "meta/links/flink", "meta/efs/secret.txt"}},
	}
	for vi, v := range variants {
		dest := filepath.Join(root, fmt.Sprintf("v%d", vi))
		wipeDir(dest)
		job := RestoreJob{Dest: dest, Choices: v.choices, Verify: true}
		if v.picks == nil {
			job.Includes = []string{vol + "/meta"}
		}
		for _, p := range v.picks {
			job.Includes = append(job.Includes, vol+"/"+p)
		}
		res, rerr := restoreImage(acc, s, job, nil)
		// The EFS file is the one file that may fail, with its reason.
		if rerr != nil && !(strings.Contains(rerr.Error(), ", 1 could not be") && strings.Contains(rerr.Error(), imagefs.EFSReason)) {
			t.Fatalf("%s: restore: %v", v.name, rerr)
		}
		t.Logf("%s: %d files, %d folders, %d verified, note %q, error %v", v.name, res.Files, res.Folders, res.Verified, res.Note, rerr)
		ch := v.choices
		w := metaWant{ACLs: !ch.IgnoreACLs, Owners: !ch.IgnoreOwnership, Streams: !ch.IgnoreXattrs, EAs: !ch.IgnoreXattrs, Attrs: !ch.IgnorePermissions, Times: !ch.NoTimes}
		tally := metaTally{}
		var keep func(string) bool
		if v.picks != nil {
			keep = func(rel string) bool {
				for _, p := range v.picks {
					if "meta/"+rel == p { // the folders above stay as new ones
						return true
					}
				}
				return false
			}
		}
		checkMeta(t, src, filepath.Join(dest, vol, "meta"), w, tally, keep)
		if v.name == "all on" {
			tally.report(t, "tui "+v.name, need...)
		} else {
			tally.report(t, "tui "+v.name)
		}
	}
}

// wipeDir removes a restored tree whatever permissions and attributes it was
// given (best effort).
func wipeDir(dir string) {
	if _, err := os.Lstat(dir); err != nil {
		return
	}
	// Links first (the restored junction points at the source folder: takeown
	// and icacls would follow it and change the source).
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && p != dir && d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			_ = os.Remove(p)
		}
		return nil
	})
	_ = exec.Command("takeown", "/f", dir, "/r", "/d", "y").Run()
	_ = exec.Command("icacls", dir, "/grant", "*S-1-5-32-544:F", "/t", "/c", "/q").Run()
	_ = exec.Command("attrib", "-r", "-h", "-s", dir+`\*`, "/s", "/d").Run()
	_ = exec.Command("cmd", "/c", "rd", "/s", "/q", dir).Run()
	_ = os.RemoveAll(dir)
}
