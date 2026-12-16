package clientcommon

import (
	"errors"
	"strings"
	"testing"
)

// TestMailWanted: which runs each -mail-on value sends a report for (issue
// #183). Empty, as in every config file written before it, is every run.
func TestMailWanted(t *testing.T) {
	ok := &MailCtx{}
	partial := &MailCtx{ReadErrors: []string{"C:\\locked.db"}}
	failed := &MailCtx{Error: errors.New("connection lost")}
	for _, c := range []struct {
		on                       string
		wantOK, wantPart, wantFl bool
	}{
		{"", true, true, true},
		{MailOnAlways, true, true, true},
		{MailOnFailure, false, true, true},
		{MailOnSuccess, true, true, false},
	} {
		if got := MailWanted(c.on, ok); got != c.wantOK {
			t.Errorf("on %q, a run that worked: %v, want %v", c.on, got, c.wantOK)
		}
		if got := MailWanted(c.on, partial); got != c.wantPart {
			t.Errorf("on %q, a partial run: %v, want %v", c.on, got, c.wantPart)
		}
		if got := MailWanted(c.on, failed); got != c.wantFl {
			t.Errorf("on %q, a failed run: %v, want %v", c.on, got, c.wantFl)
		}
	}
}

func TestMailOnProblemAndFor(t *testing.T) {
	for _, on := range []string{"", "always", "failure", "success"} {
		if p := MailOnProblem("smtp", on); p != "" {
			t.Errorf("%q: %s", on, p)
		}
	}
	for _, on := range []string{"Failure", "errors", "never", "fail"} {
		p := MailOnProblem("smtp: mails[1]", on)
		if !strings.HasPrefix(p, `smtp: mails[1]: "on" is "`+on+`"`) || !strings.Contains(p, "always, failure or success") {
			t.Errorf("%q: %q", on, p)
		}
	}
	if MailOnFor("", "failure") != "failure" || MailOnFor("always", "failure") != "always" || MailOnFor("", "") != "" {
		t.Error("a pair's own value must win, else the block's")
	}
}
