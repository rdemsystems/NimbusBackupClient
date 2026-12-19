//go:build darwin && cgo

package webui

import "testing"

func TestValidMacAccount(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"alice", true},
		{"alice@pbstest.internal", true},
		{`PBSTEST\alice`, true},
		{"", false},
		{`\alice`, false},
		{`PBSTEST\`, false},
		{`A\B\alice`, false},
		{"a/b", false},
		{"a:b", false},
		{"a\nb", false},
	} {
		if got := validMacAccount(c.name); got != c.ok {
			t.Errorf("validMacAccount(%q) = %v, want %v", c.name, got, c.ok)
		}
	}
}
