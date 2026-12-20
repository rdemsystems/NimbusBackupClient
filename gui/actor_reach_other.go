//go:build !windows

package main

// checkWebReach: outside Windows a share is a folder mounted for the system,
// read with the mount's own credentials, so a link to it reaches no server
// as the computer itself; nothing more is checked.
func checkWebReach(path string) error { return nil }

// webLinkGuard: nothing is asked about links outside Windows (actor.linkGuard).
var webLinkGuard func(dir string) string
