package webui

import (
	"errors"
	"strings"
	"testing"
)

func fakeRun(answers map[string]string) func(string, ...string) (string, error) {
	return func(name string, args ...string) (string, error) {
		if out, ok := answers[name+" "+strings.Join(args, " ")]; ok {
			return out, nil
		}
		return "", errors.New("exit status 1")
	}
}

func TestWinbindDomains(t *testing.T) {
	run := fakeRun(map[string]string{
		"wbinfo --own-domain": "PBSTEST\n",
		"wbinfo -m":           "BUILTIN\nPBSTEST-ADC-WB\nPBSTEST\nPARTNER\n",
		"wbinfo -D PBSTEST":   "Name              : PBSTEST\nAlt_Name          : pbstest.internal\nSID               : S-1-5-21-1\n",
		"wbinfo -D PARTNER":   "Name              : PARTNER\nAlt_Name          : corp.partner.example\n",
		"wbinfo -D BUILTIN":   "Name              : BUILTIN\nAlt_Name          : \n",
	})
	got := WinbindDomains(run)
	if len(got) != 2 || got["pbstest"] != "pbstest.internal" || got["partner"] != "corp.partner.example" {
		t.Errorf("WinbindDomains: %v", got)
	}
	if got := WinbindDomains(fakeRun(nil)); len(got) != 0 {
		t.Errorf("no winbind: %v", got)
	}
}

func TestMacDomains(t *testing.T) {
	show := "Active Directory Forest          = pbstest.internal\nActive Directory Domain          = pbstest.internal\nComputer Account                 = pbstest-mac$\n"
	got := MacDomains(fakeRun(map[string]string{"dsconfigad -show": show, "dscl localhost -list /Active Directory": "PBSTEST\n"}))
	if len(got) != 1 || got["pbstest"] != "pbstest.internal" {
		t.Errorf("MacDomains: %v", got)
	}
	// Two nodes: which short name is the bound domain's is not known.
	if got := MacDomains(fakeRun(map[string]string{"dsconfigad -show": show, "dscl localhost -list /Active Directory": "PBSTEST\nOTHER\n"})); len(got) != 0 {
		t.Errorf("two nodes: %v", got)
	}
	if got := MacDomains(fakeRun(nil)); len(got) != 0 {
		t.Errorf("not bound: %v", got)
	}
}

func TestResolveGroupGID(t *testing.T) {
	run := fakeRun(map[string]string{
		`getent group -- PBSTEST\Salvanza Admins`: "salvanza admins@pbstest.internal:*:1868801110:alice\n",
		"getent group -- broken":                  "broken:*:x:\n",
	})
	if gid, ok := ResolveGroupGID(run, `PBSTEST\Salvanza Admins`); !ok || gid != 1868801110 {
		t.Errorf("resolved: %d %v", gid, ok)
	}
	for _, name := range []string{"", "-x", "27", "broken", "nobody"} {
		if _, ok := ResolveGroupGID(run, name); ok {
			t.Errorf("%q resolved", name)
		}
	}
}

func TestDomainCache(t *testing.T) {
	n := 0
	c := &domainCache{read: func() map[string]string { n++; return nil }}
	if m := c.get(); m == nil || len(m) != 0 {
		t.Errorf("empty: %v", m)
	}
	c.get()
	if n != 1 {
		t.Errorf("read %d times", n)
	}
}
