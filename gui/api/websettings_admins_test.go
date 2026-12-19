package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWebSettingsAdminGroupsAndDirectory(t *testing.T) {
	if got := ParseGroupList(" domain admins ;Salvanza Admins,DOMAIN ADMINS,\n,"); len(got) != 2 || got[0] != "domain admins" || got[1] != "Salvanza Admins" {
		t.Errorf("ParseGroupList: %q", got)
	}
	ok := WebSettings{Auth: WebAuthDirectory, AdminGroups: []string{"domain admins", `PBSTEST\Salvanza Admins`, "admins@pbstest.internal"},
		Directory: &WebDirectory{URLs: []string{"ldaps://dc1", "LDAP://dc2"}, User: "{user}@pbstest.internal"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, w := range map[string]WebSettings{
		"colon":        {AdminGroups: []string{"a:b"}},
		"no name":      {AdminGroups: []string{`CORP\`}},
		"no domain":    {AdminGroups: []string{"admins@"}},
		"two domains":  {AdminGroups: []string{`CORP\admins@corp.example`}},
		"comma":        {AdminGroups: []string{"a,b"}},
		"empty":        {AdminGroups: []string{" "}},
		"control":      {AdminGroups: []string{"a\tb"}},
		"too long":     {AdminGroups: []string{strings.Repeat("g", 257)}},
		"plain server": {Directory: &WebDirectory{URLs: []string{"http://dc1"}}},
		"form no user": {Directory: &WebDirectory{User: "cn=admin"}},
		"line break":   {Directory: &WebDirectory{Base: "dc=x\ndc=y"}},
		"unknown auth": {Auth: "pam"},
		"too many":     {AdminGroups: strings.Split(strings.Repeat("g,", MaxAdminGroups)+"last", ",")},
	} {
		if err := w.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The setting's JSON names, which the app's page uses.
	b, _ := json.Marshal(ok)
	for _, k := range []string{`"admin_groups"`, `"directory"`, `"urls"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s missing from %s", k, b)
		}
	}
	if (&WebDirectory{URLs: []string{"ldaps://a"}, Base: "dc=x", AdminGroup: "g", BindDN: "cn=r"}).Ready() == "" {
		t.Error("a service account without its password file is not ready")
	}
}
