package webui

import (
	"strings"
	"testing"
)

func TestMatchGroup(t *testing.T) {
	known := map[string]string{"pbstest": "pbstest.internal"}
	cases := []struct {
		want, have string
		domains    map[string]string
		ok         bool
	}{
		{"domain admins", "domain admins", nil, true},
		{"Domain Admins", "domain admins@pbstest.internal", nil, true},
		{"domain admins", `PBSTEST\Domain Admins`, nil, true},
		{"domain admins@pbstest.internal", "domain admins@PBSTEST.internal.", nil, true},
		{`PBSTEST\domain admins`, `pbstest\Domain Admins`, nil, true},
		// The short name and the DNS name are one domain only when the
		// system says so, never guessed from the first label.
		{"domain admins@pbstest.internal", `PBSTEST\domain admins`, nil, false},
		{`PBSTEST\domain admins`, "domain admins@pbstest.internal", nil, false},
		{"domain admins@pbstest.internal", `PBSTEST\domain admins`, known, true},
		{`PBSTEST\domain admins`, "domain admins@pbstest.internal", known, true},
		{`PBSTEST\x`, "x@pbstest.evil.example", nil, false},
		{`PBSTEST\x`, "x@pbstest.evil.example", known, false},
		{"x@pbstest.internal", `PBSTEST\x`, map[string]string{"pbstest": "pbstest.evil.example"}, false},
		{`CORP\domain admins`, "domain admins@corp.partner.example", nil, false},
		{"domain admins@corp.example", `CORP\domain admins`, nil, false},
		{`PBSTEST\domain admins`, "domain admins@other.internal", known, false},
		{"domain admins@pbstest.internal", "domain admins", known, false},
		{"Salvanza Admins", "salvanza admins@pbstest.internal", nil, true},
		{"salvanza admins", "salvanza", nil, false},
		{"", "", nil, false},
		{"admins", "domain admins", nil, false},
	}
	for _, c := range cases {
		if got := MatchGroup(c.want, c.have, c.domains); got != c.ok {
			t.Errorf("MatchGroup(%q, %q, %v) = %v, want %v", c.want, c.have, c.domains, got, c.ok)
		}
	}
}

func TestQualifiedForms(t *testing.T) {
	p := AdminPolicy{Domains: map[string]string{"pbstest": "pbstest.internal"}}
	got := strings.Join(p.QualifiedForms("Salvanza Admins@pbstest.internal"), "|")
	if got != `Salvanza Admins@pbstest.internal|PBSTEST\Salvanza Admins|Salvanza Admins@pbstest.internal` {
		t.Errorf("DNS form: %q", got)
	}
	got = strings.Join(p.QualifiedForms(`PBSTEST\Salvanza Admins`), "|")
	if got != `PBSTEST\Salvanza Admins|Salvanza Admins@pbstest.internal|PBSTEST\Salvanza Admins` {
		t.Errorf("short form: %q", got)
	}
	if f := p.QualifiedForms("Salvanza Admins@other.example"); len(f) != 1 {
		t.Errorf("unknown domain: %q", f)
	}
	if f := p.QualifiedForms("Salvanza Admins"); f != nil {
		t.Errorf("no domain: %q", f)
	}
}

func TestExtraAdmin(t *testing.T) {
	p := AdminPolicy{Groups: []string{"Salvanza Admins"}}
	if ok, _ := p.ExtraAdmin([]string{"users", "sudo", "wheel", "admin"}); ok {
		t.Error("the built-in groups are not extra groups (they are matched by number, by the caller)")
	}
	if ok, g := p.ExtraAdmin([]string{"domain users@pbstest.internal", "salvanza admins@pbstest.internal"}); !ok || g != "salvanza admins@pbstest.internal" {
		t.Errorf("extra group: %v %q", ok, g)
	}
	if ok, _ := (AdminPolicy{}).ExtraAdmin([]string{"domain admins@pbstest.internal"}); ok {
		t.Error("no extra groups set: a directory group does not count")
	}
}

func TestSudoAllowsAll(t *testing.T) {
	head := "Matching Defaults entries for alice on host:\n    env_reset, mail_badpass\n\nUser alice may run the following commands on host:\n"
	cases := []struct {
		out string
		ok  bool
	}{
		{head + "    (ALL : ALL) ALL\n", true},
		{head + "    (ALL) NOPASSWD: ALL\n", true},
		{head + "    (root) ALL\n", true},
		{head + "    (ALL : ALL) NOPASSWD: SETENV: ALL\n", true},
		{head + "    (ALL) /usr/bin/systemctl restart nginx\n", false},
		{head + "    (www-data) ALL\n", false},
		{"User alice is not allowed to run sudo on host.\n", false},
		// A Defaults line that looks like a rule does not count.
		{"Matching Defaults entries for alice on host:\n    (ALL) ALL\n", false},
		{"", false},
	}
	for _, c := range cases {
		if got := SudoAllowsAll(c.out); got != c.ok {
			t.Errorf("SudoAllowsAll(%q) = %v, want %v", c.out, got, c.ok)
		}
	}
}
