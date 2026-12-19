package webui

import "testing"

func TestMatchGroup(t *testing.T) {
	cases := []struct {
		want, have string
		ok         bool
	}{
		{"domain admins", "domain admins", true},
		{"Domain Admins", "domain admins@pbstest.internal", true},
		{"domain admins", `PBSTEST\Domain Admins`, true},
		{"domain admins@pbstest.internal", `PBSTEST\domain admins`, true},
		{`PBSTEST\domain admins`, "domain admins@pbstest.internal", true},
		{`PBSTEST\domain admins`, "domain admins@other.internal", false},
		{"domain admins@pbstest.internal", "domain admins", false},
		{"Salvanza Admins", "salvanza admins@pbstest.internal", true},
		{"salvanza admins", "salvanza", false},
		{"", "", false},
		{"admins", "domain admins", false},
	}
	for _, c := range cases {
		if got := MatchGroup(c.want, c.have); got != c.ok {
			t.Errorf("MatchGroup(%q, %q) = %v, want %v", c.want, c.have, got, c.ok)
		}
	}
}

func TestAdminByGroups(t *testing.T) {
	p := AdminPolicy{Groups: []string{"Salvanza Admins"}}
	if ok, g := p.AdminByGroups([]string{"users", "sudo"}); !ok || g != "sudo" {
		t.Errorf("sudo member: %v %q", ok, g)
	}
	if ok, _ := p.AdminByGroups([]string{"Sudo", "WHEEL"}); ok {
		t.Error("the built-in groups match by their exact local name only")
	}
	if ok, _ := p.AdminByGroups([]string{"sudo@pbstest.internal"}); ok {
		t.Error("a directory group named sudo is not the local sudo group")
	}
	if ok, g := p.AdminByGroups([]string{"domain users@pbstest.internal", "salvanza admins@pbstest.internal"}); !ok || g != "salvanza admins@pbstest.internal" {
		t.Errorf("extra group: %v %q", ok, g)
	}
	if ok, _ := (AdminPolicy{}).AdminByGroups([]string{"domain admins@pbstest.internal"}); ok {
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
