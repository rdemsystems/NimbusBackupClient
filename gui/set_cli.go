package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

// Command-line Undelete and Roll back, on the same engine as the GUI's pages,
// for a Backup Set defined in the GUI:
//
//	salvanza-svc -list-sets
//	salvanza-svc -undelete "<set>" [-days N] [-to DIR] [-dry-run] [-no-verify]
//	             [-folder DIR ...] [-confirm-folder DIR ...]
//	salvanza-svc -rollback "<set>" [-at "2026-10-10 14:30"] [-policy replace|missing|exact]
//	             [-backup-first] [-dry-run] [-yes] [-no-verify]
//	             [-folder DIR ...] [-confirm-folder DIR ...]
//	salvanza-svc -list-rollbacks "<set>"
//	salvanza-svc -undo-rollback "<set>" -created <time from -list-rollbacks>
//	salvanza-svc -delete-rollback-copies "<set>" -created <time from -list-rollbacks>
//
// -folder (machine sets, once per folder) works on that folder and its
// subfolders only, for this run, instead of the set's folders for Undelete
// and Roll back; the set is not changed. A roll back of a system folder or
// the root of a drive, and an undelete in the root of a drive, also need
// -confirm-folder with the same folder (runFolderGuardOf), except for
// -dry-run, which changes nothing.
//
// The service program (a console program on Windows) and the Linux GUI
// program both take them; runSetCLI returns false when none of them is on
// the command line. A set is named by its name (any case) or its id.

type setOpResult struct {
	success bool
	message string
}

func runSetCLI(args []string) bool {
	cmd := ""
	for _, a := range args {
		switch strings.TrimLeft(a, "-") {
		case "list-sets", "undelete", "rollback", "list-rollbacks", "undo-rollback", "delete-rollback-copies":
			if cmd == "" {
				cmd = strings.TrimLeft(a, "-")
			}
		}
	}
	if cmd == "" {
		return false
	}
	os.Exit(setCLI(cmd, args))
	return true
}

// stringList is a flag that may be given more than once (-folder,
// -confirm-folder), each value in turn.
type stringList []string

func (s *stringList) String() string { return strings.Join(*s, ", ") }

func (s *stringList) Set(v string) error {
	*s = append(*s, v)
	return nil
}

// setFlags are the command line's options (newSetFlags).
type setFlags struct {
	listSets, backupFirst, dryRun, yes, noVerify *bool

	undelete, rollback, to, at, policy *string

	listRollbacks, undoRollback, deleteCopies, created *string

	days *int

	folders, confirmFolders stringList
}

// newSetFlags is the command line's flag set and where it puts each option.
func newSetFlags() (*flag.FlagSet, *setFlags) {
	fs := flag.NewFlagSet("sets", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	f := &setFlags{}
	f.listSets = fs.Bool("list-sets", false, "list the Backup Sets")
	f.undelete = fs.String("undelete", "", "Backup Set to undelete files for (name or id)")
	f.rollback = fs.String("rollback", "", "Backup Set to roll back (name or id)")
	f.days = fs.Int("days", 0, "undelete: also look at the snapshots of the last N days (0: the newest only)")
	f.to = fs.String("to", "", "undelete: restore under this folder instead of where the files were")
	f.at = fs.String("at", "", `roll back: to the newest backup at or before this local time ("2026-10-10 14:30"); default the newest`)
	f.policy = fs.String("policy", "replace", "roll back: replace (missing and changed), missing (missing only) or exact (also remove files added since)")
	f.backupFirst = fs.Bool("backup-first", false, "roll back: run the set once before changing anything")
	f.dryRun = fs.Bool("dry-run", false, "only show what would be done")
	f.yes = fs.Bool("yes", false, "roll back without asking")
	f.noVerify = fs.Bool("no-verify", false, "do not verify the restored files")
	f.listRollbacks = fs.String("list-rollbacks", "", "Backup Set whose earlier roll backs to list (name or id)")
	f.undoRollback = fs.String("undo-rollback", "", "Backup Set whose roll back to undo (name or id); needs -created")
	f.deleteCopies = fs.String("delete-rollback-copies", "", "Backup Set whose roll back safety copies to delete (name or id); needs -created")
	f.created = fs.String("created", "", "undo-rollback, delete-rollback-copies: the roll back's time as -list-rollbacks prints it")
	fs.Var(&f.folders, "folder", "undelete, rollback of a machine set: only this folder and its subfolders, for this run only (once per folder; the set is not changed)")
	fs.Var(&f.confirmFolders, "confirm-folder", "with -folder: a system folder or the root of a drive given again, exactly, to go ahead with it")
	return fs, f
}

// errSetFlagsSaid is a command line the flag package refused, and has said
// why already.
type errSetFlagsSaid struct{ err error }

func (e errSetFlagsSaid) Error() string { return e.err.Error() }

// parseSetFlags reads the command line's options, and refuses
// -confirm-folder without -folder, and either with a command other than
// -undelete and -rollback.
func parseSetFlags(cmd string, args []string) (*setFlags, error) {
	fs, f := newSetFlags()
	if err := fs.Parse(args); err != nil {
		return nil, errSetFlagsSaid{err}
	}
	if len(f.confirmFolders) > 0 && len(f.folders) == 0 {
		return nil, fmt.Errorf("-confirm-folder goes with -folder")
	}
	if len(f.folders) > 0 && cmd != "undelete" && cmd != "rollback" {
		return nil, fmt.Errorf("-folder goes with -undelete or -rollback")
	}
	return f, nil
}

// cliRunFolderWarnings are the lines that say what a run of kind does in
// each folder chosen for it that needs a warning (runFolderGuardOf): a
// system folder or drive root to roll back, a drive root to undelete in.
func cliRunFolderWarnings(kind string, folders []RunFolderInfo) []string {
	var out []string
	for _, f := range folders {
		if !runFolderGuardOf(kind, f.Class, "cli").warn {
			continue
		}
		what := "Undelete puts back the files the backup has there and that are gone now, with the owners and permissions it recorded"
		if kind == "rollback" {
			what = "Roll back replaces the files there that have changed since the backup with the backup's versions, and restores the missing ones; exact also removes the files added since"
			if f.Class == folderSystem {
				what += ". This can stop the system or its programs from working"
			}
		}
		out = append(out, fmt.Sprintf("Warning: %s is %s. %s.", quotePath(f.Path), classWords(f.Class), what))
	}
	return out
}

// cliRunFolderStop is why a run of kind on folders stops before it changes
// anything: a system folder or root without its -confirm-folder ("" to go
// on). The start checks the same (checkRunFolderGuards with cliActor).
func cliRunFolderStop(kind string, folders []RunFolderInfo, confirms []string) string {
	if err := checkRunFolderGuards(nil, cliActor, kind, "", folders, RunFolders{Confirm: confirms}); err != nil {
		return err.Error()
	}
	return ""
}

func setCLI(cmd string, args []string) int {
	f, err := parseSetFlags(cmd, args)
	if err != nil {
		if _, said := err.(errSetFlagsSaid); !said {
			fmt.Fprintln(os.Stderr, err)
		}
		return 2
	}

	a := NewApp()
	a.mode = api.ModeStandalone
	a.headless = true

	jobs, err := a.GetScheduledJobs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Cannot read the Backup Sets:", err)
		return 1
	}
	if *f.listSets {
		for _, j := range jobs {
			what := strings.Join(j.BackupDirs, ", ")
			if j.BackupType == "machine" {
				what = "machine: " + strings.Join(j.DriveLetters, ", ")
			}
			fmt.Printf("%-30s  %s  (%s)\n", j.Name, j.ID, what)
		}
		return 0
	}
	name := *f.undelete
	switch cmd {
	case "rollback":
		name = *f.rollback
	case "list-rollbacks":
		name = *f.listRollbacks
	case "undo-rollback":
		name = *f.undoRollback
	case "delete-rollback-copies":
		name = *f.deleteCopies
	}
	var job *ScheduledJob
	for i := range jobs {
		if jobs[i].ID == name || strings.EqualFold(jobs[i].Name, name) {
			job = &jobs[i]
			break
		}
	}
	if job == nil {
		fmt.Fprintf(os.Stderr, "No Backup Set called %q (-list-sets lists them)\n", name)
		return 1
	}

	done := make(chan setOpResult, 1)
	lastLine := time.Time{}
	a.cliProgress = func(pct float64, msg string) {
		if time.Since(lastLine) >= time.Second {
			lastLine = time.Now()
			fmt.Printf("%3.0f%%  %s\n", pct*100, msg)
		}
	}
	a.cliDone = done
	wait := func() int {
		r := <-done
		fmt.Println(r.message)
		if !r.success {
			return 1
		}
		return 0
	}

	// Only these folders: checked first, and stopped before anything is
	// looked at when a folder needs -confirm-folder that is not there.
	folders := []string(f.folders)
	var infos []RunFolderInfo
	if len(folders) > 0 {
		chk, err := a.checkRunFoldersFor(cliActor, job.ID, folders)
		if err != nil {
			fmt.Fprintln(os.Stderr, "-folder:", err)
			return 1
		}
		infos = chk.Folders
		fmt.Printf("Only these folders, for this run: %s\n", strings.Join(runFolderPaths(infos), ", "))
		for _, l := range cliRunFolderWarnings(cmd, infos) {
			fmt.Println(l)
		}
		if !*f.dryRun {
			if why := cliRunFolderStop(cmd, infos, f.confirmFolders); why != "" {
				fmt.Fprintln(os.Stderr, why)
				fmt.Fprintln(os.Stderr, "Nothing was changed.")
				return 2
			}
		}
	}
	run := RunFolders{Folders: folders, Confirm: f.confirmFolders}

	switch cmd {
	case "list-rollbacks", "undo-rollback", "delete-rollback-copies":
		return rollbackRecordsCLI(a, cmd, job, *f.created)

	case "undelete":
		fmt.Printf("Looking for files of %q that are in its backups but not on disk...\n", job.Name)
		scan, err := a.scanUndeleteRunFor(cliActor, job.ID, *f.days, folders)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Undelete scan:", err)
			return 1
		}
		var total uint64
		for _, file := range scan.Files {
			total += file.Size
			gone := "since the last backup"
			if file.GoneByUnix > 0 {
				gone = "between " + time.Unix(file.SnapshotUnix, 0).Format("2006-01-02 15:04") + " and " + time.Unix(file.GoneByUnix, 0).Format("2006-01-02 15:04")
			}
			line := fmt.Sprintf("  %s/%s  (%s, deleted %s)", file.Folder, file.Path, formatByteSize(file.Size), gone)
			if file.MovedTo != "" {
				line += "  [probably moved to " + file.MovedTo + "]"
			}
			if file.Link != "" && *f.to == "" {
				line += "  [not restored: a symbolic link or junction is on the way or in the place: " + file.Link + "]"
			}
			fmt.Println(line)
		}
		fmt.Printf("%d files (%s) from %d snapshot(s)", len(scan.Files), formatByteSize(total), scan.SnapshotsChecked)
		if scan.Unknown > 0 {
			fmt.Printf("; %d more under folders that could not be read", scan.Unknown)
		}
		fmt.Println()
		if line := linkedLine(scan.LinkCount, scan.LinkBytes, scan.Links); line != "" && *f.to == "" {
			fmt.Println(line)
		}
		if len(scan.NotOpened) > 0 {
			fmt.Printf("Not checked: %s (couldn't open as the logged in user)\n", strings.Join(scan.NotOpened, ", "))
		}
		if *f.dryRun || len(scan.Files) == 0 {
			return 0
		}
		var items []UndeleteItem
		for _, file := range scan.Files {
			if file.MovedTo != "" {
				continue // as in the GUI: a likely move is not restored unless picked
			}
			items = append(items, UndeleteItem{Archive: file.Archive, Path: file.Path, SnapshotUnix: file.SnapshotUnix})
		}
		if len(items) == 0 {
			fmt.Println("Nothing to restore (only probable moves).")
			return 0
		}
		if _, err := a.undeleteRunFor(cliActor, job.ID, items, *f.to, !*f.noVerify, run); err != nil {
			fmt.Fprintln(os.Stderr, "Undelete:", err)
			return 1
		}
		return wait()

	case "rollback":
		switch *f.policy {
		case rollbackReplace, rollbackMissing, rollbackExact:
		default:
			fmt.Fprintf(os.Stderr, "-policy must be replace, missing or exact, not %q\n", *f.policy)
			return 2
		}
		snaps, err := a.listSetSnapshotsRunFor(cliActor, job.ID, folders)
		if err != nil || len(snaps) == 0 {
			fmt.Fprintln(os.Stderr, "No backups of this set to roll back to:", err)
			return 1
		}
		pick := snaps[0] // newest first
		if *f.at != "" {
			when, err := time.ParseInLocation("2006-01-02 15:04", *f.at, time.Local)
			if err != nil {
				fmt.Fprintf(os.Stderr, "-at %q: use \"YYYY-MM-DD HH:MM\"\n", *f.at)
				return 2
			}
			found := false
			for _, s := range snaps {
				if s.Unix <= when.Unix() {
					pick, found = s, true
					break
				}
			}
			if !found {
				fmt.Fprintln(os.Stderr, "There is no backup at or before", *f.at)
				return 1
			}
		}
		fmt.Printf("Comparing %q with its backup of %s...\n", job.Name, time.Unix(pick.Unix, 0).Format("2006-01-02 15:04"))
		pv, err := a.previewRollbackRunFor(cliActor, job.ID, pick.Unix, folders)
		if err != nil {
			fmt.Fprintln(os.Stderr, "Roll back preview:", err)
			return 1
		}
		restore := pv.MissingCount + pv.ChangedCount
		if *f.policy == rollbackMissing {
			restore = pv.MissingCount
		}
		remove := 0
		if *f.policy == rollbackExact {
			remove = pv.NewCount
		}
		fmt.Printf("  missing now: %d files (%s)\n  changed since: %d files (%s)\n  added since: %d files (%s)\n  unchanged: %d\n",
			pv.MissingCount, formatByteSize(pv.MissingBytes), pv.ChangedCount, formatByteSize(pv.ChangedBytes),
			pv.NewCount, formatByteSize(pv.NewBytes), pv.Unchanged)
		// Left as they are for a link (previewLinks): not in the counts above
		// nor in the policy's totals.
		if n, b := pv.linkedFor(*f.policy); n > 0 {
			fmt.Println("  " + linkedLine(n, b, pv.Links))
		}
		if len(pv.NotOpened) > 0 {
			fmt.Printf("  left alone: %s (couldn't open as the logged in user)\n", strings.Join(pv.NotOpened, ", "))
		}
		fmt.Printf("Policy %s: %d files restored or replaced, %d removed; everything replaced or removed is kept in %s for Undo.\n",
			*f.policy, restore, remove, strings.Join(pv.SafetyFolders, ", "))
		if *f.dryRun {
			return 0
		}
		if restore == 0 && remove == 0 {
			fmt.Println("Nothing to do.")
			return 0
		}
		if !*f.yes {
			fmt.Print("Type yes to roll back: ")
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if strings.TrimSpace(strings.ToLower(line)) != "yes" {
				fmt.Println("Not rolled back.")
				return 1
			}
		}
		if _, err := a.rollbackRunFor(cliActor, job.ID, pick.Unix, *f.policy, *f.backupFirst, pv.NewCount, !*f.noVerify, run); err != nil {
			fmt.Fprintln(os.Stderr, "Roll back:", err)
			return 1
		}
		return wait()
	}
	return 2
}

// linkedLine says how many files (n, of size bytes) a roll back or an
// undelete to where they were leaves as they are, because a symbolic link or
// junction is on the way or in the place, and names the links found (the
// first few). "" for none.
func linkedLine(n int, size uint64, links []string) string {
	if n == 0 {
		return ""
	}
	files := "files"
	if n == 1 {
		files = "file"
	}
	const named = 5
	label := "link"
	if len(links) > 1 {
		label = "links"
	}
	shown := strings.Join(links, ", ")
	if len(links) > named {
		shown = strings.Join(links[:named], ", ") + fmt.Sprintf(" and %d more", len(links)-named)
	}
	return fmt.Sprintf("not restored, a symbolic link or junction is on the way or in the place: %d %s (%s; %s: %s)", n, files, formatByteSize(size), label, shown)
}

// rollbackRecordsCLI lists a set's earlier roll backs (one tab-separated
// ROLLBACK line each: time, status, policy, files moved aside, removed,
// restored, bytes kept), or undoes one or deletes its safety copies, the one
// made at the -created time.
func rollbackRecordsCLI(a *App, cmd string, job *ScheduledJob, created string) int {
	records, err := a.ListRollbacks(job.ID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Roll backs:", err)
		return 1
	}
	if cmd == "list-rollbacks" {
		for _, r := range records {
			fmt.Printf("ROLLBACK\t%s\t%s\t%s\t%d\t%d\t%d\t%d\n", r.Created, r.Status, r.Policy, r.Moved, r.Removed, r.Restored, r.Bytes)
		}
		fmt.Printf("%d earlier roll back(s) of %q\n", len(records), job.Name)
		return 0
	}
	if created == "" {
		fmt.Fprintln(os.Stderr, "-created is needed: use the time -list-rollbacks prints")
		return 2
	}
	for _, r := range records {
		if r.Created != created {
			continue
		}
		if cmd == "undo-rollback" {
			msg, err := a.UndoRollback(r.Path)
			if err != nil {
				fmt.Fprintln(os.Stderr, "Undo roll back:", err)
				return 1
			}
			fmt.Println(msg)
			return 0
		}
		if err := a.DeleteRollbackCopies(r.Path); err != nil {
			fmt.Fprintln(os.Stderr, "Delete the safety copies:", err)
			return 1
		}
		fmt.Printf("Deleted the safety copies of the roll back of %s; it can no longer be undone.\n", created)
		return 0
	}
	fmt.Fprintf(os.Stderr, "No roll back of %q was made at %s (-list-rollbacks lists them)\n", job.Name, created)
	return 1
}
