package main

// Snapshot and datastore management, as proxmox-backup-client does it:
// snapshot forget, notes, protected and upload-log; group forget and move;
// prune; garbage-collect; change-owner; namespace list, create, delete and
// move; status; task list, log and stop. All are plain calls of the PBS API,
// made through pbscommon (datastore_admin.go), which the app and the text
// window use as well.

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"pbscommon"
)

// libRef is a group or snapshot as pbscommon names it.
func libRef(s snapshotRef) pbscommon.SnapshotRef {
	r := pbscommon.SnapshotRef{Type: s.Type, ID: s.ID}
	if !s.isGroup() {
		r.Time = s.Time.Unix()
	}
	return r
}

// mgmtCommand starts a management command: its options, line and client.
func mgmtCommand(spec cmdSpec, args []string, withKey, withOutput bool, extra func(fs *flag.FlagSet)) (*pbsOpts, []string, *pbscommon.PBSClient) {
	fs := flag.NewFlagSet(spec.name, flag.ContinueOnError)
	o := &pbsOpts{}
	o.register(fs, withKey, withOutput)
	if extra != nil {
		extra(fs)
	}
	pos := spec.parse(fs, args)
	if err := o.resolve(); err != nil {
		fail(spec.name, err)
	}
	c, err := o.client()
	if err != nil {
		fail(spec.name, err)
	}
	return o, pos, c
}

func mustRef(name, arg string, needSnapshot, needGroup bool) snapshotRef {
	ref, err := parseSnapshotRef(arg, needSnapshot, needGroup)
	if err != nil {
		fail(name, err)
	}
	return ref
}

func snapshotForgetMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot>", summary: "Removes (forgets) one snapshot, as proxmox-backup-client snapshot forget.", min: 1, max: 1}
	_, pos, c := mgmtCommand(spec, args, false, false, nil)
	ref := mustRef(name, pos[0], true, false)
	if err := c.ForgetSnapshot(libRef(ref)); err != nil {
		fail(name, err)
	}
}

func notesShowMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot>", summary: "Prints a snapshot's notes, as proxmox-backup-client snapshot notes show.", min: 1, max: 1}
	o, pos, c := mgmtCommand(spec, args, false, true, nil)
	ref := mustRef(name, pos[0], true, false)
	raw, err := c.SnapshotNotesRaw(libRef(ref))
	if err != nil {
		fail(name, err)
	}
	var notes any
	_ = json.Unmarshal(raw, &notes)
	if o.outputFormat == "text" {
		if s, ok := notes.(string); ok {
			fmt.Fprintln(stdout, s)
		}
		return
	}
	if err := printJSON(stdout, map[string]any{"notes": notes}, o.outputFormat); err != nil {
		fail(name, err)
	}
}

func notesUpdateMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot> <notes>", summary: "Sets a snapshot's notes (the first line is its comment), as proxmox-backup-client snapshot notes update.\nA notes argument of - reads them from standard input.", min: 2, max: 2}
	_, pos, c := mgmtCommand(spec, args, false, false, nil)
	ref := mustRef(name, pos[0], true, false)
	notes := pos[1]
	if notes == "-" {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			fail(name, err)
		}
		notes = string(b)
	}
	if err := c.SetSnapshotNotes(libRef(ref), notes); err != nil {
		fail(name, err)
	}
}

func protectedShowMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot>", summary: "Prints whether a snapshot is protected (true or false), as proxmox-backup-client snapshot protected show.", min: 1, max: 1}
	o, pos, c := mgmtCommand(spec, args, false, true, nil)
	ref := mustRef(name, pos[0], true, false)
	raw, err := c.SnapshotProtectedRaw(libRef(ref))
	if err != nil {
		fail(name, err)
	}
	var v any
	_ = json.Unmarshal(raw, &v)
	if o.outputFormat == "text" {
		if b, ok := v.(bool); ok {
			fmt.Fprintln(stdout, b)
		}
		return
	}
	if err := printJSON(stdout, map[string]any{"protected": v}, o.outputFormat); err != nil {
		fail(name, err)
	}
}

// parseBoolArg reads a true or false argument as the official client takes
// it (true, false, 1, 0, yes, no, on, off).
func parseBoolArg(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "1", "true", "yes", "on", "y":
		return true, nil
	case "0", "false", "no", "off", "n":
		return false, nil
	}
	return false, fmt.Errorf("%q is not true or false", s)
}

func protectedUpdateMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot> <true|false>", summary: "Protects a snapshot from pruning and removal (true), or lets it be removed again (false), as proxmox-backup-client snapshot protected update.", min: 2, max: 2}
	_, pos, c := mgmtCommand(spec, args, false, false, nil)
	ref := mustRef(name, pos[0], true, false)
	on, err := parseBoolArg(pos[1])
	if err != nil {
		fail(name, err)
	}
	if err := c.SetSnapshotProtected(libRef(ref), on); err != nil {
		fail(name, err)
	}
}

func uploadLogMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<snapshot> <logfile>", summary: "Attaches a log file to a snapshot as client.log.blob, as proxmox-backup-client snapshot upload-log\n(for example the output of the backup run that made it). With -crypt-mode encrypt and a key\nit is encrypted; otherwise it is stored as it is.", min: 2, max: 2}
	o, pos, c := mgmtCommand(spec, args, true, false, nil)
	ref := mustRef(name, pos[0], true, false)
	data, err := os.ReadFile(pos[1])
	if err != nil {
		fail(name, err)
	}
	crypt, err := o.crypt()
	if err != nil {
		fail(name, err)
	}
	if o.cryptMode != pbscommon.CryptModeEncrypt && o.cryptMode != "" {
		crypt = nil // none and sign-only store the log as it is, as the official client
	}
	if err := c.UploadSnapshotLog(libRef(ref), data, crypt); err != nil {
		fail(name, err)
	}
}

func groupForgetMain(name string, args []string) {
	var yes bool
	spec := cmdSpec{name: name, args: "<group>", summary: "Removes a backup group with all its snapshots, as proxmox-backup-client group forget.\nIt asks first; -yes answers yes (for scripts).", min: 1, max: 1}
	_, pos, c := mgmtCommand(spec, args, false, false, func(fs *flag.FlagSet) {
		fs.BoolVar(&yes, "yes", false, "Do not ask: remove the group")
	})
	ref := mustRef(name, pos[0], false, true)
	g := libRef(ref)
	raw, err := c.ListSnapshotsRaw(&g)
	if err != nil {
		fail(name, err)
	}
	list, _ := rows(raw)
	if !yes {
		fmt.Fprintf(os.Stderr, "Delete group %q with %d snapshot(s)? [y/N]: ", ref.String(), len(list))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Abort.")
			return
		}
	}
	if err := c.ForgetGroup(g); err != nil {
		if strings.Contains(err.Error(), "ENOENT") {
			fail(name, errors.New("unable to find backup group"))
		}
		fail(name, err)
	}
	fmt.Fprintln(stdout, "Successfully deleted group!")
}

func groupMoveMain(name string, args []string) {
	var target string
	var merge bool
	spec := cmdSpec{name: name, args: "<group>", summary: "Moves a backup group to another namespace of the datastore, as proxmox-backup-client group move.", min: 1, max: 1}
	o, pos, c := mgmtCommand(spec, args, false, true, func(fs *flag.FlagSet) {
		fs.StringVar(&target, "target-ns", "", "The namespace to move the group to (empty: the root)")
		fs.BoolVar(&merge, "merge-group", true, "Merge into a group of the same name there (needs the same owner and no snapshot at the same time)")
	})
	ref := mustRef(name, pos[0], false, true)
	if err := viewTaskResult(o, c)(c.MoveGroup(libRef(ref), target, merge)); err != nil {
		fail(name, err)
	}
}

func pruneMain() {
	name := "prune"
	var dryRun, quiet bool
	keep := map[string]*int{}
	spec := cmdSpec{name: name, args: "<group>", summary: "Removes the snapshots of a group that the keep rules do not keep, as proxmox-backup-client prune.\n-dry-run only shows what would be removed. Protected snapshots are always kept.", min: 1, max: 1}
	o, pos, c := mgmtCommand(spec, os.Args[1:], false, true, func(fs *flag.FlagSet) {
		fs.BoolVar(&dryRun, "dry-run", false, "Show what prune would do, but remove nothing")
		fs.BoolVar(&quiet, "quiet", false, "Show only what is removed")
		for _, k := range []string{"keep-last", "keep-hourly", "keep-daily", "keep-weekly", "keep-monthly", "keep-yearly"} {
			k := k
			fs.Func(k, "Keep this many snapshots ("+strings.TrimPrefix(k, "keep-")+")", func(v string) error {
				n, err := strconv.Atoi(v)
				if err != nil || n < 1 {
					return fmt.Errorf("-%s takes a number of 1 or more", k)
				}
				keep[k] = &n
				return nil
			})
		}
	})
	ref := mustRef(name, pos[0], false, true)
	if len(keep) == 0 {
		fail(name, pbscommon.ErrNoKeepRule)
	}
	rules := pbscommon.KeepRules{}
	for k, v := range keep {
		switch k {
		case "keep-last":
			rules.Last = *v
		case "keep-hourly":
			rules.Hourly = *v
		case "keep-daily":
			rules.Daily = *v
		case "keep-weekly":
			rules.Weekly = *v
		case "keep-monthly":
			rules.Monthly = *v
		case "keep-yearly":
			rules.Yearly = *v
		}
	}
	raw, err := c.PruneGroupRaw(libRef(ref), rules, dryRun)
	if err != nil {
		fail(name, err)
	}
	list, err := rows(raw)
	if err != nil {
		fail(name, err)
	}
	if quiet {
		var removed []map[string]any
		for _, r := range list {
			if b, _ := r["keep"].(bool); !b {
				removed = append(removed, r)
			}
		}
		list = removed
	}
	sortRows(list, "backup-type", "backup-id", "backup-time")
	if o.outputFormat != "text" {
		if list == nil {
			list = []map[string]any{}
		}
		if err := printJSON(stdout, list, o.outputFormat); err != nil {
			fail(name, err)
		}
		return
	}
	t := table{headers: []string{"snapshot", "date", "action"}}
	for _, r := range list {
		s := snapshotRef{Type: str(r, "backup-type"), ID: str(r, "backup-id"), Time: time.Unix(num(r, "backup-time"), 0)}
		action := "remove"
		if b, _ := r["keep"].(bool); b {
			action = "keep"
		}
		t.add(s.String(), epochText(num(r, "backup-time")), action)
	}
	t.write(stdout)
}

func garbageCollectMain() {
	spec := cmdSpec{name: "garbage-collect", summary: "Starts garbage collection on the datastore and shows its log until it ends, as proxmox-backup-client garbage-collect.\nWith -output-format json only the task's ID is printed.", max: 0}
	o, _, c := mgmtCommand(spec, os.Args[1:], false, true, nil)
	if err := viewTaskResult(o, c)(c.StartGarbageCollection()); err != nil {
		fail(spec.name, err)
	}
}

func changeOwnerMain() {
	spec := cmdSpec{name: "change-owner", args: "<group> <new-owner>", summary: "Gives a backup group another owner (a user or API token), as proxmox-backup-client change-owner.", min: 2, max: 2}
	_, pos, c := mgmtCommand(spec, os.Args[1:], false, false, nil)
	ref := mustRef(spec.name, pos[0], false, true)
	if err := c.ChangeGroupOwner(libRef(ref), pos[1]); err != nil {
		fail(spec.name, err)
	}
}

func statusMain() {
	spec := cmdSpec{name: "status", summary: "Shows the datastore's size, use and free space, as proxmox-backup-client status.", max: 0}
	o, _, c := mgmtCommand(spec, os.Args[1:], false, true, nil)
	raw, err := c.DatastoreStatusRaw()
	if err != nil {
		fail(spec.name, err)
	}
	if o.outputFormat != "text" {
		if err := printJSON(stdout, raw, o.outputFormat); err != nil {
			fail(spec.name, err)
		}
		return
	}
	var st map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&st); err != nil {
		fail(spec.name, err)
	}
	total := num(st, "total")
	pct := func(k string) string {
		v := num(st, k)
		if total == 0 {
			return strconv.FormatInt(v, 10)
		}
		return fmt.Sprintf("%d %8s", v, fmt.Sprintf(" (%d %%)", (v+total/200)*100/total))
	}
	t := table{headers: []string{"total", "used", "avail"}, noHeader: true}
	t.add(pct("total"), pct("used"), pct("avail"))
	t.write(stdout)
}

func namespaceListMain(name string, args []string) {
	var depth int
	spec := cmdSpec{name: name, args: "[namespace]", summary: "Lists the namespaces of the datastore, or those below one, as proxmox-backup-client namespace list.", max: 1}
	o, pos, c := mgmtCommand(spec, args, false, true, func(fs *flag.FlagSet) {
		fs.IntVar(&depth, "max-depth", -1, "How many levels down to list (default: all)")
	})
	parent := o.namespace
	if len(pos) == 1 {
		parent = strings.Trim(pos[0], "/")
	}
	raw, err := c.ListNamespacesRaw(parent, depth)
	if err != nil {
		fail(name, err)
	}
	if o.outputFormat != "text" {
		if err := printJSON(stdout, map[string]json.RawMessage{"data": raw}, o.outputFormat); err != nil {
			fail(name, err)
		}
		return
	}
	list, err := rows(raw)
	if err != nil {
		fail(name, err)
	}
	for _, n := range list {
		ns := str(n, "ns")
		if ns == "" {
			continue
		}
		if cm := str(n, "comment"); cm != "" {
			fmt.Fprintf(stdout, "%s (%s)\n", ns, cm)
		} else {
			fmt.Fprintln(stdout, ns)
		}
	}
}

// nsArg is the namespace a namespace command works on: its argument, or
// -ns, or PBS_NAMESPACE.
func nsArg(o *pbsOpts, pos []string) string {
	if len(pos) == 1 {
		return strings.Trim(pos[0], "/")
	}
	return o.namespace
}

func namespaceCreateMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<namespace>", summary: "Creates a namespace (its parent must exist), as proxmox-backup-client namespace create.", max: 1}
	o, pos, c := mgmtCommand(spec, args, false, false, nil)
	if err := c.CreateNamespace(nsArg(o, pos)); err != nil {
		fail(name, err)
	}
}

func namespaceDeleteMain(name string, args []string) {
	var deleteGroups bool
	spec := cmdSpec{name: name, args: "<namespace>", summary: "Removes an empty namespace, or with -delete-groups everything in it, as proxmox-backup-client namespace delete.", max: 1}
	o, pos, c := mgmtCommand(spec, args, false, false, func(fs *flag.FlagSet) {
		fs.BoolVar(&deleteGroups, "delete-groups", false, "Also remove every backup group in it and below it")
	})
	if err := c.DeleteNamespace(nsArg(o, pos), deleteGroups); err != nil {
		fail(name, err)
	}
}

func namespaceMoveMain(name string, args []string) {
	var target string
	var depth int
	var deleteSource, merge bool
	spec := cmdSpec{name: name, args: "<namespace>", summary: "Moves a namespace with its contents elsewhere in the datastore, as proxmox-backup-client namespace move.", max: 1}
	o, pos, c := mgmtCommand(spec, args, false, true, func(fs *flag.FlagSet) {
		fs.StringVar(&target, "target-ns", "", "Where to move it")
		fs.IntVar(&depth, "max-depth", -1, "How many levels down to move (default: all)")
		fs.BoolVar(&deleteSource, "delete-source", true, "Remove the source namespace after moving its contents")
		fs.BoolVar(&merge, "merge-groups", true, "Merge into groups of the same name there")
	})
	if err := viewTaskResult(o, c)(c.MoveNamespace(nsArg(o, pos), target, depth, deleteSource, merge)); err != nil {
		fail(name, err)
	}
}

func taskListMain(name string, args []string) {
	var limit int
	var all bool
	spec := cmdSpec{name: name, summary: "Lists the running server tasks of this login on the datastore, as proxmox-backup-client task list.", max: 0}
	o, _, c := mgmtCommand(spec, args, false, true, func(fs *flag.FlagSet) {
		fs.IntVar(&limit, "limit", 50, "The most tasks to list (1 to 1000)")
		fs.BoolVar(&all, "all", false, "Also list tasks that have ended")
	})
	if limit < 1 || limit > 1000 {
		fail(name, errors.New("-limit is 1 to 1000"))
	}
	raw, err := c.ListTasksRaw(all, limit, o.authID)
	if err != nil {
		fail(name, err)
	}
	list, err := rows(raw)
	if err != nil {
		fail(name, err)
	}
	if o.outputFormat != "text" {
		if err := printJSON(stdout, list, o.outputFormat); err != nil {
			fail(name, err)
		}
		return
	}
	t := table{headers: []string{"starttime", "endtime", "upid", "status"}}
	for _, r := range list {
		status := str(r, "status")
		if status == "" && r["endtime"] == nil {
			status = "running"
		}
		t.add(epochText(num(r, "starttime")), epochText(num(r, "endtime")), str(r, "upid"), status)
	}
	t.write(stdout)
}

func taskLogMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<upid>", summary: "Shows a server task's log, following it until the task ends, as proxmox-backup-client task log.", min: 1, max: 1}
	_, pos, c := mgmtCommand(spec, args, false, false, nil)
	if err := followTask(c, pos[0], stdout); err != nil {
		fail(name, err)
	}
}

func taskStopMain(name string, args []string) {
	spec := cmdSpec{name: name, args: "<upid>", summary: "Asks the server to stop a task, as proxmox-backup-client task stop.", min: 1, max: 1}
	_, pos, c := mgmtCommand(spec, args, false, false, nil)
	if err := c.StopTask(pos[0]); err != nil {
		fail(name, err)
	}
}

// viewTaskResult handles a call that started a server task: with text
// output it shows the task's log until the task ends (an error when it
// failed); otherwise it prints the task's ID. It takes what the call
// returned: viewTaskResult(o, c)(c.StartGarbageCollection()).
func viewTaskResult(o *pbsOpts, c *pbscommon.PBSClient) func(upid string, err error) error {
	return func(upid string, err error) error {
		if err != nil {
			return err
		}
		if o.outputFormat != "text" {
			return printJSON(stdout, upid, o.outputFormat)
		}
		return followTask(c, upid, stdout)
	}
}

// followTask prints a task's log lines as they come and returns when the
// task has ended, with an error when it did not end OK.
func followTask(c *pbscommon.PBSClient, upid string, w io.Writer) error {
	return c.FollowTask(upid, w)
}
