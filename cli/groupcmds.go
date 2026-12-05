package main

// Commands with commands of their own (snapshot list, catalog dump), as the
// official client groups them.

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// subCommand is one command below a group command.
type subCommand struct {
	name, summary string
	run           func(name string, args []string)
}

// runGroup runs the command below group named by the first argument.
func runGroup(group, summary string, subs []subCommand) {
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "help" || args[0] == "-help" || args[0] == "--help" || args[0] == "-h" {
		groupUsage(os.Stdout, group, summary, subs)
		if len(args) == 0 {
			os.Exit(1)
		}
		return
	}
	for _, s := range subs {
		if s.name == args[0] {
			s.run(group+" "+s.name, args[1:])
			return
		}
	}
	fmt.Fprintf(os.Stderr, "salvanza-cli %s: unknown command %q\n\n", group, args[0])
	groupUsage(os.Stderr, group, summary, subs)
	os.Exit(1)
}

func groupUsage(w io.Writer, group, summary string, subs []subCommand) {
	var b strings.Builder
	fmt.Fprintf(&b, "Usage: salvanza-cli %s <command> [options]\n\n%s\n\nCommands:\n", group, summary)
	for _, s := range subs {
		fmt.Fprintf(&b, "  %-20s %s\n", s.name, s.summary)
	}
	fmt.Fprintf(&b, "\n'salvanza-cli %s <command> -help' lists a command's options.\n", group)
	_, _ = io.WriteString(w, b.String())
}

func snapshotSubs() []subCommand {
	return []subCommand{
		{"list", "list the snapshots, of one group or all", snapshotListMain},
		{"files", "list the files of a snapshot", snapshotFilesMain},
		{"forget", "remove a snapshot", snapshotForgetMain},
		{"notes", "show or update a snapshot's notes (show, update)", nestedGroup("snapshot notes", "A snapshot's notes.", []subCommand{
			{"show", "print the notes", notesShowMain},
			{"update", "set the notes", notesUpdateMain},
		})},
		{"protected", "show or set a snapshot's protection (show, update)", nestedGroup("snapshot protected", "A snapshot's protection from pruning and removal.", []subCommand{
			{"show", "print true or false", protectedShowMain},
			{"update", "set true or false", protectedUpdateMain},
		})},
		{"upload-log", "attach a log file to a snapshot", uploadLogMain},
	}
}

// nestedGroup is a command with commands of its own below a group command
// (snapshot notes show).
func nestedGroup(group, summary string, subs []subCommand) func(string, []string) {
	return func(_ string, args []string) {
		save := os.Args
		os.Args = append([]string{save[0]}, args...)
		defer func() { os.Args = save }()
		runGroup(group, summary, subs)
	}
}

func groupMain() {
	runGroup("group", "Backup groups, as proxmox-backup-client group.", []subCommand{
		{"forget", "remove a group with all its snapshots", groupForgetMain},
		{"move", "move a group to another namespace", groupMoveMain},
	})
}

func namespaceMain() {
	runGroup("namespace", "Namespaces of the datastore, as proxmox-backup-client namespace.", []subCommand{
		{"list", "list the namespaces", namespaceListMain},
		{"create", "create a namespace", namespaceCreateMain},
		{"delete", "remove a namespace", namespaceDeleteMain},
		{"move", "move a namespace", namespaceMoveMain},
	})
}

func taskMain() {
	runGroup("task", "Server tasks, as proxmox-backup-client task.", []subCommand{
		{"list", "list the running tasks (with -all, ended ones too)", taskListMain},
		{"log", "show a task's log until it ends", taskLogMain},
		{"stop", "stop a task", taskStopMain},
	})
}

func snapshotMain() {
	runGroup("snapshot", "Snapshots on the server, as proxmox-backup-client snapshot.", snapshotSubs())
}

func catalogMain() {
	runGroup("catalog", "The catalog of a snapshot, as proxmox-backup-client catalog.", []subCommand{
		{"dump", "print the catalog: every folder, file and link", func(_ string, args []string) { catalogDumpMain(args) }},
	})
}
