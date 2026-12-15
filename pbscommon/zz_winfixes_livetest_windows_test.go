//go:build windows

package pbscommon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Opt-in (PBS_WINFIXES=1) tests on a real NTFS drive, run elevated or as
// SYSTEM: the mandatory integrity label and the audit list of files, folders
// and links, a link's own protected permissions, and the names that differ
// only in case. PBS_WINFIXES_DIR keeps the trees there (cleared at the start)
// so icacls /save can be run over them afterwards.

func winfixesOn(t *testing.T) string {
	t.Helper()
	if os.Getenv("PBS_WINFIXES") == "" {
		t.Skip("set PBS_WINFIXES=1 (needs an NTFS drive, elevated)")
	}
	base := os.Getenv("PBS_WINFIXES_DIR")
	if base == "" {
		return t.TempDir()
	}
	dir := filepath.Join(base, t.Name())
	_ = os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

var (
	reLabel = regexp.MustCompile(`\(ML;[^)]*\)`)
	reAudit = regexp.MustCompile(`\(AU;[^)]*\)`)
)

// readSDDL reads owner, group, access list, label and, with the Security
// privilege, the audit list of path itself (a link, never its target).
func readSDDL(t *testing.T, p string) string {
	t.Helper()
	access := uint32(windows.READ_CONTROL)
	si := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION | labelSecurityInformation)
	if EnableSecurityPrivilege() {
		access |= windows.ACCESS_SYSTEM_SECURITY
		si |= windows.SACL_SECURITY_INFORMATION
	}
	h, err := OpenLinkHandle(p, access)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer windows.CloseHandle(h)
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, si)
	if err != nil {
		t.Fatalf("read security of %s: %v", p, err)
	}
	return sd.String()
}

func daclPart(s string) string {
	i := strings.Index(s, "D:")
	if i < 0 {
		return ""
	}
	if j := strings.Index(s[i:], "S:"); j >= 0 {
		return s[i : i+j]
	}
	return s[i:]
}

// setSACL sets the label (labelSecurityInformation) or the audit list of p
// from an SDDL "S:..." string.
func setSACL(t *testing.T, p, sddl string, info windows.SECURITY_INFORMATION) {
	t.Helper()
	EnableSecurityPrivilege()
	enablePrivilege("SeRelabelPrivilege")
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, info, nil, nil, nil, sacl); err != nil {
		t.Fatalf("set %s on %s: %v", sddl, p, err)
	}
}

func setLinkDACL(t *testing.T, p, sddl string, protected bool) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	si := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION)
	if protected {
		si |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	h, err := OpenLinkHandle(p, windows.READ_CONTROL|windows.WRITE_DAC)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, si, nil, nil, dacl, nil); err != nil {
		t.Fatalf("set DACL on %s: %v", p, err)
	}
}

// setLinkLabel sets the integrity label of the link itself.
func setLinkLabel(t *testing.T, p, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	sacl, _, err := sd.SACL()
	if err != nil {
		t.Fatal(err)
	}
	h, err := OpenLinkHandle(p, windows.READ_CONTROL|windows.WRITE_OWNER)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, labelSecurityInformation, nil, nil, nil, sacl); err != nil {
		t.Fatalf("label %s on %s: %v", sddl, p, err)
	}
}

func runCmd(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		if strings.Contains(string(out), "privilege") {
			t.Skipf("cannot do this here: %s", out)
		}
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

type fixElem struct {
	name      string // archive path
	label     bool   // a label ACE was set
	audit     bool   // an audit ACE was set
	protected bool   // a protected DACL of its own (links)
}

// restoreWith restores archive into dest as a restore does (every step of
// RestoreChoices.FinishRestore) and returns what it said.
func restoreWith(t *testing.T, archive []byte, meta *BackupFileMeta, dest string, parallel bool) (RestoreFinish, []PXARExtractedFile) {
	t.Helper()
	pr := NewPXARReader(archive)
	c := RestoreChoices{}
	c.PrepareReader(pr, nil, meta)
	rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
	var files []PXARExtractedFile
	var err error
	if parallel {
		files, err = pr.ExtractWithRewriterParallel(rw, nil, false, 3)
	} else {
		files, err = pr.ExtractWithRewriter(rw, nil, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	fin, err := c.FinishRestore(files, meta)
	if err != nil {
		t.Fatal(err)
	}
	return fin, files
}

func TestWinFixesLabelsAuditAndLinks(t *testing.T) {
	root := winfixesOn(t)
	if !EnableSecurityPrivilege() {
		t.Skip("needs the Security privilege (elevated or SYSTEM)")
	}
	EnableBackupPrivilege() // as a backup does
	src := filepath.Join(root, "src")
	for _, d := range []string{"targets/d", "links", "lowdir"} {
		if err := os.MkdirAll(filepath.Join(src, filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	wf := func(rel, content string) string {
		p := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	low := wf("low.txt", "low")
	runCmd(t, "icacls", low, "/setintegritylevel", "low")
	runCmd(t, "icacls", filepath.Join(src, "lowdir"), "/setintegritylevel", "(OI)(CI)low")
	wf("lowdir/inner.txt", "inner")
	med := wf("med.txt", "medium")
	setSACL(t, med, "S:(ML;;NW;;;ME)", labelSecurityInformation)
	high := wf("high.txt", "high")
	setSACL(t, high, "S:(ML;;NW;;;HI)", labelSecurityInformation)
	aud := wf("audit.txt", "audit")
	setSACL(t, aud, "S:(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION)
	both := wf("both.txt", "both")
	setSACL(t, both, "S:(AU;SAFA;FA;;;BU)", windows.SACL_SECURITY_INFORMATION)
	setSACL(t, both, "S:(ML;;NW;;;LW)", labelSecurityInformation)
	wf("plain.txt", "plain")
	wf("targets/t.txt", "target")

	runCmd(t, "cmd", "/c", "mklink", filepath.Join(src, "links", "sym-file"), `..\targets\t.txt`)
	runCmd(t, "cmd", "/c", "mklink", "/D", filepath.Join(src, "links", "sym-dir"), `..\targets\d`)
	runCmd(t, "cmd", "/c", "mklink", "/J", filepath.Join(src, "links", "junction"), filepath.Join(src, "targets", "d"))
	runCmd(t, "cmd", "/c", "mklink", filepath.Join(src, "links", "sym-file2"), `..\targets\t.txt`)
	const prot = "D:P(A;;FA;;;BA)(A;;FR;;;SY)(A;;0x1200a9;;;WD)"
	for _, l := range []string{"sym-file", "sym-dir", "junction"} {
		setLinkDACL(t, filepath.Join(src, "links", l), prot, true)
	}
	// Only the administrators named (nobody else may even read it): a backup
	// run as SYSTEM reads it only with its backup right.
	runCmd(t, "cmd", "/c", "mklink", filepath.Join(src, "links", "sym-admin"), `..\targets\t.txt`)
	setLinkDACL(t, filepath.Join(src, "links", "sym-admin"), "D:P(A;;FA;;;BA)", true)
	runCmd(t, "cmd", "/c", "mklink", "/D", filepath.Join(src, "links", "dir-admin"), `..\targets\d`)
	setLinkDACL(t, filepath.Join(src, "links", "dir-admin"), "D:P(A;;FA;;;BA)", true)
	// A low label on a link of its own, with a protected list.
	runCmd(t, "cmd", "/c", "mklink", filepath.Join(src, "links", "sym-low"), `..\targets\t.txt`)
	setLinkDACL(t, filepath.Join(src, "links", "sym-low"), prot, true)
	setLinkLabel(t, filepath.Join(src, "links", "sym-low"), "S:(ML;;NW;;;LW)")
	// Not protected: a custom list of its own.
	setLinkDACL(t, filepath.Join(src, "links", "sym-file2"), "D:(A;;FA;;;BA)(A;;FR;;;SY)(A;;0x1200a9;;;LA)", false)

	elems := []fixElem{
		{name: "low.txt", label: true},
		{name: "lowdir", label: true},
		{name: "lowdir/inner.txt", label: true},
		{name: "med.txt", label: true},
		{name: "high.txt", label: true},
		{name: "audit.txt", audit: true},
		{name: "both.txt", label: true, audit: true},
		{name: "plain.txt"},
		{name: "links/sym-file", protected: true},
		{name: "links/sym-dir", protected: true},
		{name: "links/junction", protected: true},
		{name: "links/sym-file2"},
		{name: "links/sym-low", label: true, protected: true},
		{name: "links/sym-admin", protected: true},
		{name: "links/dir-admin", protected: true},
	}
	archive, _, meta := backUp(t, src)
	for _, parallel := range []bool{false, true} {
		dest := filepath.Join(root, map[bool]string{false: "seq", true: "par"}[parallel])
		fin, files := restoreWith(t, archive, meta, dest, parallel)
		for _, f := range files {
			if f.Skipped {
				t.Errorf("parallel=%v: skipped %s: %s", parallel, f.Path, f.SkipReason())
			}
		}
		for _, l := range fin.Meta.DetailLines() {
			t.Logf("parallel=%v: %s", parallel, l)
		}
		t.Logf("parallel=%v: %+v", parallel, fin.Meta)
		// Each kind counted on its own: 7 labels (low.txt, lowdir, inner.txt,
		// med.txt, high.txt, both.txt, the link), 2 audit lists.
		if m := fin.Meta; m.LabelApplied != 7 || m.LabelFailed != 0 || m.SACLApplied != 2 || m.SACLFailed != 0 || m.SACLSkipped != 0 {
			t.Errorf("parallel=%v: counts: labels %d put back, %d failed; audit lists %d put back, %d failed, %d skipped; want 7, 0; 2, 0, 0",
				parallel, m.LabelApplied, m.LabelFailed, m.SACLApplied, m.SACLFailed, m.SACLSkipped)
		}
		for _, e := range elems {
			sp := filepath.Join(src, filepath.FromSlash(e.name))
			dp := filepath.Join(dest, filepath.FromSlash(e.name))
			ss, ds := readSDDL(t, sp), readSDDL(t, dp)
			var bad []string
			if e.label {
				if want, got := reLabel.FindString(ss), reLabel.FindString(ds); want == "" || want != got {
					bad = append(bad, fmt.Sprintf("label %q, restored %q", want, got))
				}
			} else if got := reLabel.FindString(ds); got != "" {
				bad = append(bad, "a label appeared: "+got)
			}
			if e.audit {
				if want, got := reAudit.FindString(ss), reAudit.FindString(ds); want == "" || want != got {
					bad = append(bad, fmt.Sprintf("audit %q, restored %q", want, got))
				}
			}
			if e.protected || strings.HasPrefix(e.name, "links/") {
				if want, got := daclPart(ss), daclPart(ds); want != got {
					bad = append(bad, fmt.Sprintf("DACL %q, restored %q", want, got))
				}
			}
			if len(bad) > 0 {
				t.Errorf("parallel=%v: %-18s FAIL %s", parallel, e.name, strings.Join(bad, "; "))
			} else {
				t.Logf("parallel=%v: %-18s ok   src %s | dest %s", parallel, e.name, ss, ds)
			}
		}
	}
}

// The label is kept and put back without the Security privilege; only the audit
// entries need it, and they are counted apart (skipped, once, not per file).
func TestWinFixesLabelWithoutSecurityPrivilege(t *testing.T) {
	root := winfixesOn(t)
	if !EnableSecurityPrivilege() {
		t.Skip("needs the Security privilege to make the audit entry (elevated or SYSTEM)")
	}
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	low := filepath.Join(src, "low.txt")
	aud := filepath.Join(src, "audit.txt")
	for _, p := range []string{low, aud} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	setSACL(t, low, "S:(ML;;NW;;;LW)", labelSecurityInformation)
	setSACL(t, aud, "S:(AU;SA;FA;;;WD)", windows.SACL_SECURITY_INFORMATION)
	archive1, _, meta1 := backUp(t, src) // with the privilege: label and audit entry
	defer secPrivState.Store(1)
	secPrivState.Store(2) // from here this process behaves as one without the privilege
	archive2, _, meta2 := backUp(t, src)
	sddlOf := func(m *BackupFileMeta, p string) string {
		for _, e := range m.Entries {
			if e.Path == p {
				return m.SDDLs[e.SDDLIdx]
			}
		}
		return ""
	}
	if !reLabel.MatchString(sddlOf(meta2, "low.txt")) {
		t.Errorf("a backup without the Security privilege lost the label: %q", sddlOf(meta2, "low.txt"))
	}
	if reAudit.MatchString(sddlOf(meta2, "audit.txt")) {
		t.Errorf("an audit entry was read without the Security privilege: %q", sddlOf(meta2, "audit.txt"))
	}
	for i, c := range []struct {
		archive []byte
		meta    *BackupFileMeta
		skipped int
	}{{archive1, meta1, 1}, {archive2, meta2, 0}} {
		dest := filepath.Join(root, fmt.Sprintf("dest%d", i))
		fin, _ := restoreWith(t, c.archive, c.meta, dest, false)
		m := fin.Meta
		t.Logf("record %d: %v", i, m.DetailLines())
		if m.LabelApplied != 1 || m.LabelFailed != 0 || m.SACLSkipped != c.skipped || m.SACLApplied != 0 {
			t.Errorf("record %d: labels %d put back, %d failed; audit lists %d put back, %d skipped; want 1, 0; 0, %d", i, m.LabelApplied, m.LabelFailed, m.SACLApplied, m.SACLSkipped, c.skipped)
		}
		secPrivState.Store(1) // to read the result in full
		if got := reLabel.FindString(readSDDL(t, filepath.Join(dest, "low.txt"))); got != "(ML;;NW;;;LW)" {
			t.Errorf("record %d: label restored as %q", i, got)
		}
		if got := reAudit.FindString(readSDDL(t, filepath.Join(dest, "audit.txt"))); got != "" {
			t.Errorf("record %d: an audit entry was put back without the privilege: %q", i, got)
		}
		secPrivState.Store(2)
	}
}

// Labels that cannot be put back are counted, and said once for the run with
// the first reason, never once per file.
func TestWinFixesLabelFailureSaidOnce(t *testing.T) {
	root := winfixesOn(t)
	var items []FileMetaItem
	for _, n := range []string{"gone1.txt", "gone2.txt", "gone3.txt"} {
		items = append(items, FileMetaItem{
			Path:  filepath.Join(root, n),
			Entry: FileMetaEntry{Path: n, SDDLIdx: 0},
			SDDLs: []string{"O:BAG:BAD:(A;;FA;;;BA)S:(ML;;NW;;;LW)"},
		})
	}
	var logged []string
	res, err := ApplyFileMetaItems(items, FileMetaApplyOptions{ACLs: true, Log: func(s string) { logged = append(logged, s) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.LabelFailed != 3 || res.LabelApplied != 0 || res.LabelErr == "" {
		t.Errorf("labels: %d failed, %d put back, reason %q", res.LabelFailed, res.LabelApplied, res.LabelErr)
	}
	lines := 0
	for _, l := range logged {
		if strings.Contains(l, "Integrity labels") {
			lines++
			t.Log(l)
		}
	}
	if lines != 1 {
		t.Errorf("%d lines about labels, want 1", lines)
	}
}

// Names that differ only in case, in a case-sensitive folder, restored (from a
// record that does not say the folder was case sensitive, as an older version
// wrote) into a folder that is not: one is written, the other is reported as
// failed with the reason, never counted as already there. Into a folder made
// case sensitive first both are written.
func TestWinFixesCaseCollision(t *testing.T) {
	root := winfixesOn(t)
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(src, "cs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := setCaseSensitive(filepath.Join(src, "cs"), true); err != nil {
		t.Skipf("case-sensitive folders are not available here: %v", err)
	}
	for _, n := range []string{"a.txt", "A.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(src, "cs", n), []byte("content of "+n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	archive, _, meta := backUp(t, src)
	for i := range meta.Entries {
		meta.Entries[i].CaseSensitive = false // as a version that did not record it
	}
	for _, overwrite := range []bool{false, true} {
		for _, parallel := range []bool{false, true} {
			dest := filepath.Join(root, fmt.Sprintf("ow%v-par%v", overwrite, parallel))
			pr := NewPXARReader(archive)
			rw := func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }
			var files []PXARExtractedFile
			var err error
			if parallel {
				files, err = pr.ExtractWithRewriterParallel(rw, nil, overwrite, 3)
			} else {
				files, err = pr.ExtractWithRewriter(rw, nil, overwrite)
			}
			if err != nil {
				t.Fatal(err)
			}
			failed, kept := 0, 0
			for _, f := range files {
				switch {
				case f.Skipped && f.Expected && f.SkipReason() == "already exists":
					kept++
				case f.Skipped && !f.Expected:
					failed++
					want := []string{"a.txt", "A.txt", "differ only in case", "fsutil file setCaseSensitiveInfo"}
					if strings.Contains(f.SkipReason(), "differs only in case") {
						// The first of the pair was still being written by a
						// worker, so its name is not known yet.
						want = []string{filepath.Base(f.Path), "fsutil file setCaseSensitiveInfo"}
						if !parallel {
							t.Errorf("the other name is missing: %s", f.SkipReason())
						}
					}
					for _, w := range want {
						if !strings.Contains(f.SkipReason(), w) {
							t.Errorf("reason lacks %q: %s", w, f.SkipReason())
						}
					}
					t.Logf("overwrite=%v parallel=%v: %s: %s", overwrite, parallel, f.Path, f.SkipReason())
				}
			}
			if failed != 1 || kept != 0 {
				t.Errorf("overwrite=%v parallel=%v: %d failed, %d kept; want 1 failed, none kept", overwrite, parallel, failed, kept)
			}
			ents, _ := os.ReadDir(filepath.Join(dest, "cs"))
			if len(ents) != 2 {
				t.Errorf("overwrite=%v parallel=%v: %d files in the folder, want 2 (one of the pair, b.txt)", overwrite, parallel, len(ents))
			}
		}
	}
	// A folder made case sensitive first holds both.
	dest := filepath.Join(root, "csdest")
	if err := os.MkdirAll(filepath.Join(dest, "cs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := setCaseSensitive(filepath.Join(dest, "cs"), true); err != nil {
		t.Fatal(err)
	}
	pr := NewPXARReader(archive)
	files, err := pr.ExtractWithRewriter(func(p string) string { return filepath.Join(dest, filepath.FromSlash(p)) }, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Skipped {
			t.Errorf("case-sensitive folder: skipped %s: %s", f.Path, f.SkipReason())
		}
	}
	if ents, _ := os.ReadDir(filepath.Join(dest, "cs")); len(ents) != 3 {
		t.Errorf("case-sensitive folder holds %d files, want 3", len(ents))
	}
}
