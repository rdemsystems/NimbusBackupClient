//go:build !windows

package main

import "testing"

// The web page's account is looked up by its user name (the home folder
// the system has for it), whatever domain it was typed with.
func TestAccountUserPart(t *testing.T) {
	for in, want := range map[string]string{`OFFICE\mick`: "mick", "mick@office.local": "mick", " mick ": "mick", "": ""} {
		if got := accountUserPart(in); got != want {
			t.Errorf("accountUserPart(%q) = %q", in, got)
		}
	}
}
