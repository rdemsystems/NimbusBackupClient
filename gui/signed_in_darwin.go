//go:build darwin

package main

import (
	"os"
	"syscall"
)

// platformSignedInSessions: on macOS the person at the screen owns
// /dev/console; at the login window root does. Fast user switching keeps
// other people's sessions in the background, but only the one at the screen
// is someone sitting down to use the Mac. Sessions over the network (ssh) do
// not own the console and are left out, as on Linux.
func platformSignedInSessions() (map[string]bool, bool) {
	fi, err := os.Stat("/dev/console")
	if err != nil {
		return nil, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil, false
	}
	if st.Uid == 0 {
		return map[string]bool{}, true
	}
	return map[string]bool{"console-" + uitoa(st.Uid): true}, true
}

func uitoa(u uint32) string {
	if u == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for u > 0 {
		i--
		b[i] = byte('0' + u%10)
		u /= 10
	}
	return string(b[i:])
}
