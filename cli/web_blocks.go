package main

// salvanza-cli webui deny, never-block, blocks and unblock: addresses that
// may never reach the web interface, those never blocked automatically, how
// long an automatic block lasts, the addresses blocked now, and lifting a
// block.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/salvanza/salvanza_client/gui/api"
)

// webAddrListMain is webui deny and webui never-block: list, add and remove
// for one of the two lists (get and set pick it out of the settings).
func webAddrListMain(name, what, about string, get func(api.WebSettings) []string, set func(*api.WebSettings, []string)) func(string, []string) {
	return func(_ string, args []string) {
		fs, tokenFile := webFlags(name)
		fs.Usage = func() {
			fmt.Fprintf(fs.Output(), `Usage: salvanza-cli %[1]s [-token-file <file>] [list]
       salvanza-cli %[1]s add <range|address>...
       salvanza-cli %[1]s remove <range|address>...
       salvanza-cli %[1]s clear

%[2]s
Ranges are CIDR (192.168.10.0/24, fd00::/64); single addresses are given
as they are. Run as administrator (Windows) or root.

Options:
`, name, about)
			fs.PrintDefaults()
		}
		_ = fs.Parse(args)
		rest := fs.Args()
		if len(rest) == 0 || rest[0] == "list" {
			if len(rest) > 1 {
				fs.Usage()
				os.Exit(2)
			}
			w := webReadSettings(*tokenFile)
			printAddrList(os.Stdout, what, get(w))
			return
		}
		change, err := addrListChange(rest)
		if err != nil {
			fmt.Fprintln(os.Stderr, "salvanza-cli "+name+":", err)
			fs.Usage()
			os.Exit(2)
		}
		webChange(*tokenFile, func(w *api.WebSettings) error {
			next, err := change(get(*w))
			if err != nil {
				return err
			}
			set(w, api.NormalAddrList(next))
			return nil
		})
	}
}

// addrListChange reads list, add, remove and clear into the change they
// make to a deny or never block list.
func addrListChange(args []string) (func([]string) ([]string, error), error) {
	entries := func() ([]string, error) {
		if len(args) < 2 {
			return nil, errors.New(args[0] + ": give at least one range or address")
		}
		var out []string
		for _, a := range args[1:] {
			for _, f := range api.ParseAllowList(a) {
				p, err := api.ParseAllowEntry(f)
				if err != nil {
					return nil, err
				}
				out = append(out, api.AllowEntryString(p))
			}
		}
		return out, nil
	}
	switch strings.ToLower(args[0]) {
	case "add":
		add, err := entries()
		if err != nil {
			return nil, err
		}
		return func(l []string) ([]string, error) { return append(append([]string(nil), l...), add...), nil }, nil
	case "remove":
		rm, err := entries()
		if err != nil {
			return nil, err
		}
		return func(l []string) ([]string, error) {
			gone := map[string]bool{}
			for _, r := range rm {
				gone[r] = true
			}
			found := map[string]bool{}
			var keep []string
			for _, e := range api.NormalAddrList(l) {
				if gone[e] {
					found[e] = true
					continue
				}
				keep = append(keep, e)
			}
			for _, r := range rm {
				if !found[r] {
					return l, fmt.Errorf("%s is not on the list", r)
				}
			}
			return keep, nil
		}, nil
	case "clear":
		if len(args) != 1 {
			return nil, errors.New("clear: nothing more is given")
		}
		return func([]string) ([]string, error) { return nil, nil }, nil
	}
	return nil, fmt.Errorf("%q is not list, add, remove or clear", args[0])
}

func printAddrList(out io.Writer, what string, l []string) {
	if len(l) == 0 {
		fmt.Fprintf(out, "%s: none\n", what)
		return
	}
	fmt.Fprintf(out, "%s:\n", what)
	for _, e := range l {
		shown := e
		if p, err := api.ParseAllowEntry(e); err == nil {
			shown = api.DescribeRange(p)
		}
		fmt.Fprintln(out, "  "+shown)
	}
}

// webReadSettings is the web setting: the running service's (with its
// environment's overrides), or the settings file's when it is stopped.
func webReadSettings(tokenFile string) api.WebSettings {
	t, err := openWebTarget(tokenFile)
	if err != nil {
		fatal(err)
	}
	if t.running {
		st, err := t.client.GetWebInterface()
		if err != nil {
			fatal(webCallErr(err))
		}
		return st.Effective
	}
	w, err := api.ReadWebSettingsFile(t.configPath)
	if err != nil {
		fatal(webCallErr(err))
	}
	return w
}

func webDenyMain(name string, args []string) {
	webAddrListMain("webui deny", "Deny list", `Addresses and ranges that may never reach the web interface, whatever the
allow list says (this computer's own addresses too, if listed): the deny
list wins. Without a word, or with list, shows it.`,
		func(w api.WebSettings) []string { return w.Deny },
		func(w *api.WebSettings, l []string) { w.Deny = l })(name, args)
}

func webNeverBlockMain(name string, args []string) {
	webAddrListMain("webui never-block", "Never blocked", `Addresses and ranges never blocked automatically after repeated incorrect
passwords, such as a trusted reverse proxy that every browser comes through
(this computer's own addresses never are). Their pauses after incorrect
passwords still apply. Without a word, or with list, shows it.`,
		func(w api.WebSettings) []string { return w.NeverBlock },
		func(w *api.WebSettings, l []string) { w.NeverBlock = l })(name, args)
}

func webBlocksMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	minutes := fs.Int("minutes", -1, fmt.Sprintf("set how long an address is blocked, in minutes (1 to %d; 0 for the default)", api.MaxBlockMinutes))
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `Usage: salvanza-cli webui blocks [-token-file <file>] [-minutes <n>]

Shows the addresses blocked now after repeated incorrect passwords (when the
block ends, and why), how long a new block lasts, and pam_faillock as the
web sign-in finds it (Linux). An address is blocked when it reaches the
limit of incorrect passwords: 3 in a row from it, for any account names,
or, where pam_faillock is used, when a browser that has not signed in here
before is stopped short of the lock of the account after incorrect
passwords from that address. A blocked address cannot open the sign-in
page or sign in; a browser already signed in from it carries on. Only that
one address is blocked, IPv6 too. This computer's own addresses and those
on the never block list are paused for 10 minutes instead. The default time is twice pam_faillock's
unlock time where it is used, else 20 minutes. salvanza-cli webui unblock
lifts a block. Run as administrator (Windows) or root.

Options:`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fs.Usage()
		os.Exit(2)
	}
	if *minutes >= 0 {
		m := *minutes
		webChange(*tokenFile, func(w *api.WebSettings) error { w.BlockMinutes = m; return nil })
		return
	}
	t, err := openWebTarget(*tokenFile)
	if err != nil {
		fatal(err)
	}
	if !t.running {
		w, err := api.ReadWebSettingsFile(t.configPath)
		if err != nil {
			fatal(webCallErr(err))
		}
		fmt.Printf("Block time:    %s\n", blockMinutesText(w.BlockMinutes, w.BlockMinutes))
		fmt.Println("The service is not running: the blocked addresses are shown when it runs.")
		return
	}
	st, err := t.client.GetWebInterface()
	if err != nil {
		fatal(webCallErr(err))
	}
	printBlocks(os.Stdout, st)
}

// blockMinutesText is the blocked address time: set (0 for the default)
// and inForce, the time it stands for now.
func blockMinutesText(set, inForce int) string {
	if set > 0 {
		return fmt.Sprintf("%d minutes", set)
	}
	if inForce > 0 {
		return fmt.Sprintf("%d minutes (the default)", inForce)
	}
	return "the default (twice pam_faillock's unlock time where it is used, else 20 minutes)"
}

// printBlocks prints pam_faillock's state, the blocked address time and the
// addresses blocked now.
func printBlocks(out io.Writer, st *api.WebStatus) {
	if fl := st.Faillock; fl != nil {
		unlock := "until an administrator unlocks it (faillock --reset)"
		if fl.UnlockSeconds > 0 {
			unlock = fmt.Sprintf("for %s", time.Duration(fl.UnlockSeconds)*time.Second)
		}
		fmt.Fprintf(out, "pam_faillock:  %d incorrect passwords within %s lock an account %s\n", fl.Deny,
			time.Duration(fl.FailIntervalSeconds)*time.Second, unlock)
		fmt.Fprintln(out, "               a browser that has not signed in here before stops one attempt short of that lock; one that has is warned first")
	}
	fmt.Fprintf(out, "Block time:    %s\n", blockMinutesText(st.Effective.BlockMinutes, st.BlockMinutes))
	if len(st.Blocks) == 0 {
		fmt.Fprintln(out, "Blocked now:   none")
		return
	}
	fmt.Fprintln(out, "Blocked now:")
	for _, b := range st.Blocks {
		fmt.Fprintf(out, "  %s until %s (since %s): %s\n", b.Addr, b.Until.Local().Format("2006-01-02 15:04:05"), b.Since.Local().Format("15:04:05"), b.Reason)
	}
	fmt.Fprintln(out, "salvanza-cli webui unblock <address> (or all) lifts a block.")
}

func webUnblockMain(name string, args []string) {
	fs, tokenFile := webFlags(name)
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), `Usage: salvanza-cli webui unblock [-token-file <file>] <address|range|all>

Lifts the automatic block of an address blocked after repeated incorrect
passwords (salvanza-cli webui blocks lists them), of every block in a range, or of
all. The access log records it. The service must be running.

Options:`)
		fs.PrintDefaults()
	}
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	t, err := openWebTarget(*tokenFile)
	if err != nil {
		fatal(err)
	}
	if !t.running {
		fatal(errors.New("the service is not running: it keeps the blocks, start it first"))
	}
	st, err := t.client.UnblockWebAddress(fs.Arg(0))
	if err != nil {
		fatal(webCallErr(err))
	}
	fmt.Println("Unblocked.")
	printBlocks(os.Stdout, st)
}
