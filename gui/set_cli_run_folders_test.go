package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// -folder and -confirm-folder may each be given more than once, go with
// -undelete and -rollback only, and -confirm-folder only with -folder.
func TestParseSetFlagsFolders(t *testing.T) {
	a := filepath.Join(t.TempDir(), "A")
	b := filepath.Join(t.TempDir(), "B")
	f, err := parseSetFlags("rollback", []string{"-rollback", "PC", "-folder", a, "-folder", b, "-confirm-folder", a, "-dry-run", "-policy", "exact"})
	if err != nil {
		t.Fatal(err)
	}
	if *f.rollback != "PC" || len(f.folders) != 2 || f.folders[0] != a || f.folders[1] != b || len(f.confirmFolders) != 1 || f.confirmFolders[0] != a || !*f.dryRun || *f.policy != "exact" {
		t.Fatalf("parsed %+v", f)
	}
	f, err = parseSetFlags("undelete", []string{"-undelete", "PC", "-days", "7", "-folder", a})
	if err != nil || *f.undelete != "PC" || *f.days != 7 || len(f.folders) != 1 || len(f.confirmFolders) != 0 {
		t.Fatalf("undelete: %+v, %v", f, err)
	}
	// Without -folder: as before.
	if f, err := parseSetFlags("undelete", []string{"-undelete", "PC"}); err != nil || len(f.folders) != 0 {
		t.Fatalf("plain undelete: %v", err)
	}
	for name, c := range map[string]struct {
		cmd  string
		args []string
		want string
	}{
		"confirm alone":      {"rollback", []string{"-rollback", "PC", "-confirm-folder", a}, "-confirm-folder goes with -folder"},
		"folder to list":     {"list-rollbacks", []string{"-list-rollbacks", "PC", "-folder", a}, "-folder goes with -undelete or -rollback"},
		"folder to undo":     {"undo-rollback", []string{"-undo-rollback", "PC", "-created", "x", "-folder", a}, "-folder goes with -undelete or -rollback"},
		"folder with no dir": {"undelete", []string{"-undelete", "PC", "-folder"}, "flag needs an argument"},
	} {
		_, err := parseSetFlags(c.cmd, c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

// The command line says what a run does in each system folder or root, and
// stops without the folder given again with -confirm-folder, exactly.
func TestCLIRunFolderStop(t *testing.T) {
	root := RunFolderInfo{Path: filepath.VolumeName(t.TempDir()) + string(filepath.Separator), Class: folderDriveRoot}
	sys := RunFolderInfo{Path: filepath.Join(root.Path, "etc"), Class: folderSystem}
	plain := RunFolderInfo{Path: filepath.Join(root.Path, "data"), Class: folderOrdinary}

	if w := cliRunFolderWarnings("rollback", []RunFolderInfo{plain}); len(w) != 0 {
		t.Errorf("warned for an ordinary folder: %q", w)
	}
	w := cliRunFolderWarnings("rollback", []RunFolderInfo{plain, sys, root})
	if len(w) != 2 || !strings.Contains(w[0], "a system folder") || !strings.Contains(w[0], "replaces the files") || !strings.Contains(w[1], "the root of a drive") {
		t.Errorf("roll back warnings %q", w)
	}
	if w := cliRunFolderWarnings("undelete", []RunFolderInfo{plain, sys, root}); len(w) != 1 || !strings.Contains(w[0], "puts back the files") || !strings.Contains(w[0], "the root of a drive") {
		t.Errorf("undelete warnings %q", w)
	}

	if why := cliRunFolderStop("rollback", []RunFolderInfo{plain}, nil); why != "" {
		t.Errorf("ordinary folder stopped: %s", why)
	}
	// An undelete in a system folder runs as it does in the app.
	if why := cliRunFolderStop("undelete", []RunFolderInfo{plain, sys}, nil); why != "" {
		t.Errorf("undelete in a system folder stopped: %s", why)
	}
	for _, c := range []struct {
		kind string
		f    RunFolderInfo
	}{{"undelete", root}, {"rollback", sys}, {"rollback", root}} {
		kind, f := c.kind, c.f
		if why := cliRunFolderStop(kind, []RunFolderInfo{plain, f}, nil); !strings.Contains(why, "-confirm-folder") {
			t.Errorf("%s %s without -confirm-folder: %q", kind, f.Class, why)
		}
		if why := cliRunFolderStop(kind, []RunFolderInfo{f}, []string{plain.Path}); !strings.Contains(why, "-confirm-folder") {
			t.Errorf("%s %s confirmed with another folder: %q", kind, f.Class, why)
		}
		if why := cliRunFolderStop(kind, []RunFolderInfo{plain, f}, []string{f.Path}); why != "" {
			t.Errorf("%s %s confirmed: %q", kind, f.Class, why)
		}
	}
	// One separator after the folder is the folder; anything else is not.
	if why := cliRunFolderStop("rollback", []RunFolderInfo{sys}, []string{sys.Path + string(filepath.Separator)}); why != "" {
		t.Errorf("system folder confirmed with a separator after it: %q", why)
	}
	for _, typed := range []string{sys.Path + string(filepath.Separator) + ".", filepath.Join(sys.Path, "x") + string(filepath.Separator) + ".."} {
		if why := cliRunFolderStop("rollback", []RunFolderInfo{sys}, []string{typed}); why == "" {
			t.Errorf("confirmed with %q", typed)
		}
	}
	if why := cliRunFolderStop("rollback", []RunFolderInfo{root}, []string{root.Path + "."}); why == "" {
		t.Errorf("root confirmed with %q", root.Path+".")
	}
}
