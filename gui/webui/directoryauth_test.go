package webui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/go-ldap/ldap/v3"
)

// fakeDir is a directory in memory: accounts (DN, password, attributes)
// and groups (DN, member DNs), answering the searches DirectoryAuth makes.
type fakeDir struct {
	users    map[string]fakeUser // by DN
	groups   map[string][]string // group DN: member DNs
	chain    bool                // answers LDAP_MATCHING_RULE_IN_CHAIN (Active Directory)
	adCode   string              // the "data" code of a refused bind
	who      string              // WhoAmI's answer, when set
	noWho    bool                // WhoAmI not supported
	netbios  string              // the domain's crossRef nETBIOSName ("" none)
	bound    string
	binds    []string
	searches []string
}

type fakeUser struct {
	password, sam, uid, upn string
	// noUPNEntry: the account binds by upn, but its entry holds no
	// userPrincipalName; hidden: not found by searches (outside the base).
	noUPNEntry, hidden bool
}

func (f *fakeDir) Bind(name, pw string) error {
	f.binds = append(f.binds, name)
	for dn, u := range f.users {
		if (name == dn || (u.upn != "" && strings.EqualFold(name, u.upn))) && pw == u.password && f.adCode == "" {
			f.bound = dn
			return nil
		}
	}
	msg := "invalid credentials"
	if f.adCode != "" {
		msg = "80090308: LdapErr: DSID-0C09044E, comment: AcceptSecurityContext error, data " + f.adCode + ", v4563"
	}
	return &ldap.Error{ResultCode: ldap.LDAPResultInvalidCredentials, Err: errors.New(msg)}
}

func (f *fakeDir) Search(req *ldap.SearchRequest) (*ldap.SearchResult, error) {
	f.searches = append(f.searches, req.BaseDN+" "+req.Filter)
	res := &ldap.SearchResult{}
	entry := func(dn string, u fakeUser) *ldap.Entry {
		upn := u.upn
		if u.noUPNEntry {
			upn = ""
		}
		return ldap.NewEntry(dn, map[string][]string{"sAMAccountName": nonEmpty(u.sam), "uid": nonEmpty(u.uid), "userPrincipalName": nonEmpty(upn)})
	}
	switch {
	case req.BaseDN == "" && req.Scope == ldap.ScopeBaseObject:
		if f.netbios != "" {
			res.Entries = append(res.Entries, ldap.NewEntry("", map[string][]string{"configurationNamingContext": {"CN=Configuration,DC=pbstest,DC=internal"}}))
		}
	case strings.HasPrefix(req.BaseDN, "CN=Partitions,"):
		if f.netbios != "" && req.BaseDN == "CN=Partitions,CN=Configuration,DC=pbstest,DC=internal" &&
			strings.Contains(req.Filter, "(dnsRoot=pbstest.internal)") {
			res.Entries = append(res.Entries, ldap.NewEntry("CN=PBSTEST,CN=Partitions,CN=Configuration,DC=pbstest,DC=internal",
				map[string][]string{"nETBIOSName": {f.netbios}}))
		}
	case strings.HasPrefix(req.Filter, "(memberOf:1.2.840.113556.1.4.1941:="):
		if !f.chain {
			return nil, &ldap.Error{ResultCode: ldap.LDAPResultInappropriateMatching, Err: errors.New("no such rule")}
		}
		gdn := strings.TrimSuffix(strings.TrimPrefix(req.Filter, "(memberOf:1.2.840.113556.1.4.1941:="), ")")
		if contains(f.groups[unescapeFilter(gdn)], req.BaseDN) {
			res.Entries = append(res.Entries, ldap.NewEntry(req.BaseDN, nil))
		}
	case strings.HasPrefix(req.Filter, "(|(member="):
		for _, m := range f.groups[req.BaseDN] {
			if strings.Contains(req.Filter, "(member="+ldap.EscapeFilter(m)+")") {
				res.Entries = append(res.Entries, ldap.NewEntry(req.BaseDN, nil))
				break
			}
		}
	case strings.Contains(req.Filter, "objectClass=group"):
		for dn := range f.groups {
			if strings.Contains(strings.ToLower(req.Filter), "(cn="+strings.ToLower(cnOf(dn))+")") {
				res.Entries = append(res.Entries, ldap.NewEntry(dn, nil))
			}
		}
	case req.Scope == ldap.ScopeBaseObject:
		if u, ok := f.users[req.BaseDN]; ok {
			res.Entries = append(res.Entries, entry(req.BaseDN, u))
		}
	default:
		for dn, u := range f.users {
			if u.hidden {
				continue
			}
			if (u.sam != "" && strings.Contains(req.Filter, "(sAMAccountName="+u.sam+")")) ||
				(u.uid != "" && strings.Contains(req.Filter, "(uid="+u.uid+")")) ||
				(u.upn != "" && !u.noUPNEntry && strings.Contains(strings.ToLower(req.Filter), "(userprincipalname="+strings.ToLower(u.upn)+")")) {
				res.Entries = append(res.Entries, entry(dn, u))
			}
		}
	}
	return res, nil
}

// WhoAmI answers as Active Directory (u:PBSTEST\sam) or OpenLDAP (dn:...)
// does, or as f.who says; f.noWho: not supported.
func (f *fakeDir) WhoAmI([]ldap.Control) (*ldap.WhoAmIResult, error) {
	if f.noWho {
		return nil, &ldap.Error{ResultCode: ldap.LDAPResultProtocolError, Err: errors.New("unsupported extended operation")}
	}
	if f.who != "" {
		return &ldap.WhoAmIResult{AuthzID: f.who}, nil
	}
	if u, ok := f.users[f.bound]; ok && u.sam != "" {
		return &ldap.WhoAmIResult{AuthzID: `u:PBSTEST\` + u.sam}, nil
	}
	return &ldap.WhoAmIResult{AuthzID: "dn:" + f.bound}, nil
}

func (f *fakeDir) Close() error { return nil }

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func cnOf(dn string) string {
	first, _, _ := strings.Cut(dn, ",")
	return strings.TrimPrefix(first, "CN=")
}

func unescapeFilter(s string) string {
	return strings.NewReplacer(`\28`, "(", `\29`, ")", `\2a`, "*", `\5c`, `\`).Replace(s)
}

func adDir() *fakeDir {
	return &fakeDir{
		chain: true,
		users: map[string]fakeUser{
			"CN=Alice,CN=Users,DC=pbstest,DC=internal": {password: "alice-pw", sam: "alice", upn: "alice@pbstest.internal"},
			"CN=Bob,CN=Users,DC=pbstest,DC=internal":   {password: "bob-pw", sam: "bob", upn: "bob@pbstest.internal"},
		},
		groups: map[string][]string{
			"CN=Salvanza Admins,CN=Users,DC=pbstest,DC=internal": {"CN=Alice,CN=Users,DC=pbstest,DC=internal"},
		},
	}
}

func newTestDirectory(t *testing.T, cfg DirectoryConfig, f *fakeDir) *DirectoryAuth {
	t.Helper()
	cfg.URLs = []string{"ldaps://dc1.pbstest.internal"}
	if cfg.BaseDN == "" {
		cfg.BaseDN = "DC=pbstest,DC=internal"
	}
	if cfg.AdminGroup == "" {
		cfg.AdminGroup = "Salvanza Admins"
	}
	d, err := NewDirectoryAuth(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d.dial = func(string) (dirConn, error) { return f, nil }
	return d
}

func TestDirectoryAuthActiveDirectory(t *testing.T) {
	for _, typed := range []string{"alice", "alice@pbstest.internal", `PBSTEST\alice`} {
		f := adDir()
		d := newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
		got, err := d.Check(typed, "alice-pw")
		if err != nil || got != "alice" {
			t.Errorf("%q: %q, %v (binds %q)", typed, got, err, f.binds)
		}
	}
	f := adDir()
	d := newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if _, err := d.Check("bob", "bob-pw"); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("bob is not in the group: %v", err)
	}
	var rf *Refusal
	if _, err := d.Check("alice", "wrong"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "incorrect") {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := d.Check("alice", ""); !errors.Is(err, ErrBadPassword) {
		t.Errorf("an empty password must never bind: %v", err)
	}
	for code, want := range map[string]string{"775": "locked out", "533": "disabled", "701": "expired", "532": "password has expired", "52e": "incorrect"} {
		f := adDir()
		f.adCode = code
		d := newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
		if _, err := d.Check("alice", "alice-pw"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, want) {
			t.Errorf("data %s: %v, want %q", code, err, want)
		}
	}
	// Another domain's account is never bound: alice@child would be a
	// different account from this directory's alice.
	for _, typed := range []string{"alice@child.pbstest.internal", "alice@other.example", "alice@pbstest.internal.evil.example"} {
		f := adDir()
		d := newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
		if _, err := d.Check(typed, "alice-pw"); !errors.Is(err, ErrBadPassword) || len(f.binds) != 0 {
			t.Errorf("%q: %v (binds %q)", typed, err, f.binds)
		}
	}
	// A short (NetBIOS) domain is not guessed from the DNS name: it must
	// be the one the directory names for the account after the bind.
	// Without a DOMAIN\name answer (Samba answers with an empty one), the
	// domain's own NetBIOS name from its crossRef decides.
	for _, c := range []struct {
		who, netbios string
		ok           bool
	}{
		{`u:PBSTEST\alice`, "", true}, {`u:OTHER\alice`, "PBSTEST", false},
		{"dn:CN=Alice,CN=Users,DC=pbstest,DC=internal", "", false}, {"", "", false},
		{"", "PBSTEST", true}, {"", "pbstest", true}, {"", "OTHER", false}, {"dn:CN=Alice,CN=Users,DC=pbstest,DC=internal", "PBSTEST", true},
	} {
		f := adDir()
		f.who = c.who
		f.noWho = c.who == ""
		f.netbios = c.netbios
		d := newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
		_, err := d.Check(`PBSTEST\alice`, "alice-pw")
		if (err == nil) != c.ok {
			t.Errorf(`PBSTEST\alice with who am I %q, NetBIOS name %q: %v`, c.who, c.netbios, err)
		}
	}
	f = adDir()
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if _, err := d.Check(`OTHER\alice`, "alice-pw"); !errors.Is(err, ErrBadPassword) {
		t.Errorf(`OTHER\alice: %v`, err)
	}
	// The entry checked must be the account the server signed in.
	f = adDir()
	f.who = `u:PBSTEST\bob`
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if _, err := d.Check("alice", "alice-pw"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "not the account") {
		t.Errorf("who am I says another account: %v", err)
	}
	// Without WhoAmI: by the UPN, else by sAMAccountName in the template's
	// domain only.
	f = adDir()
	f.noWho = true
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if got, err := d.Check("alice", "alice-pw"); err != nil || got != "alice" {
		t.Errorf("no WhoAmI: %q, %v", got, err)
	}
	f = adDir()
	f.noWho = true
	f.users["CN=Alice,CN=Users,DC=pbstest,DC=internal"] = fakeUser{password: "alice-pw", sam: "alice", noUPNEntry: true, upn: "alice@pbstest.internal"}
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if got, err := d.Check("alice", "alice-pw"); err != nil || got != "alice" {
		t.Errorf("no UPN attribute: %q, %v", got, err)
	}
	f = adDir()
	f.noWho = true
	// alice2 binds (its implicit UPN) but is outside the base; the only
	// alice2 found is in another domain.
	f.users["CN=Alice2,DC=child,DC=pbstest,DC=internal"] = fakeUser{password: "x", sam: "alice2", noUPNEntry: true, hidden: true, upn: "alice2@pbstest.internal"}
	f.users["CN=Alice2,CN=Users,DC=pbstest,DC=other"] = fakeUser{sam: "alice2"}
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal"}, f)
	if _, err := d.Check("alice2", "x"); err == nil {
		t.Error("an entry of another domain was taken for the account")
	}
	// The group by its DN, nested through the chain rule.
	f = adDir()
	f.groups["CN=Domain Admins,CN=Users,DC=pbstest,DC=internal"] = []string{"CN=Bob,CN=Users,DC=pbstest,DC=internal"}
	d = newTestDirectory(t, DirectoryConfig{UserTemplate: "{user}@pbstest.internal", AdminGroup: "CN=Domain Admins,CN=Users,DC=pbstest,DC=internal"}, f)
	if got, err := d.Check("bob", "bob-pw"); err != nil || got != "bob" {
		t.Errorf("group by DN: %q, %v", got, err)
	}
}

func TestDirectoryAuthLDAP(t *testing.T) {
	f := &fakeDir{
		users: map[string]fakeUser{
			"uid=carol,ou=people,dc=pbstest,dc=internal": {password: "carol-pw", uid: "carol"},
			"uid=dan,ou=people,dc=pbstest,dc=internal":   {password: "dan-pw", uid: "dan"},
			"cn=reader,dc=pbstest,dc=internal":           {password: "reader-pw"},
		},
		groups: map[string][]string{
			"CN=salvanza-admins,ou=groups,dc=pbstest,dc=internal": {"uid=carol,ou=people,dc=pbstest,dc=internal"},
		},
	}
	tmpl := DirectoryConfig{UserTemplate: "uid={user},ou=people,dc=pbstest,dc=internal", BaseDN: "dc=pbstest,dc=internal", AdminGroup: "salvanza-admins"}
	d := newTestDirectory(t, tmpl, f)
	if got, err := d.Check("carol", "carol-pw"); err != nil || got != "carol" {
		t.Errorf("DN template: %q, %v", got, err)
	}
	if _, err := d.Check("dan", "dan-pw"); !errors.Is(err, ErrNotAdmin) {
		t.Errorf("dan: %v", err)
	}
	// An entry with neither sAMAccountName nor uid is refused, even in the
	// group: its session could not be checked again by name; and the name
	// typed is never tested (memberUid).
	f.users["uid=erin,ou=people,dc=pbstest,dc=internal"] = fakeUser{password: "erin-pw"}
	f.groups["CN=salvanza-admins,ou=groups,dc=pbstest,dc=internal"] = append(f.groups["CN=salvanza-admins,ou=groups,dc=pbstest,dc=internal"], "uid=erin,ou=people,dc=pbstest,dc=internal")
	f.searches = nil
	if got, err := d.Check("erin", "erin-pw"); !errors.Is(err, ErrBadPassword) || !strings.Contains(err.Error(), "neither sAMAccountName nor uid") {
		t.Errorf("no uid attribute: %q, %v", got, err)
	}
	for _, s := range f.searches {
		if strings.Contains(s, "memberUid") {
			t.Errorf("memberUid tested with the typed name: %s", s)
		}
	}
	// A name that would change the DN is escaped, so it binds as nobody.
	if _, err := d.Check("carol,ou=people", "carol-pw"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("DN injection: %v", err)
	}
	search := DirectoryConfig{BindDN: "cn=reader,dc=pbstest,dc=internal", BindPassword: "reader-pw", BaseDN: "dc=pbstest,dc=internal", AdminGroup: "salvanza-admins"}
	d = newTestDirectory(t, search, f)
	if got, err := d.Check("carol", "carol-pw"); err != nil || got != "carol" {
		t.Errorf("search: %q, %v (binds %q)", got, err, f.binds)
	}
	if _, err := d.Check("nobody", "x"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("unknown account: %v", err)
	}
	// A filter injection finds nothing.
	if _, err := d.Check("*", "carol-pw"); !errors.Is(err, ErrBadPassword) {
		t.Errorf("filter injection: %v", err)
	}
	for _, s := range f.searches {
		if strings.Contains(s, "(uid=*)") {
			t.Errorf("unescaped filter: %s", s)
		}
	}
}

func TestDirectoryAuthUnreachable(t *testing.T) {
	d, err := NewDirectoryAuth(DirectoryConfig{URLs: []string{"ldaps://a.invalid", "ldap://b.invalid"}, UserTemplate: "{user}@x", BaseDN: "dc=x", AdminGroup: "g"})
	if err != nil {
		t.Fatal(err)
	}
	var dialed []string
	d.dial = func(u string) (dirConn, error) { dialed = append(dialed, u); return nil, fmt.Errorf("refused") }
	if _, err := d.Check("alice", "pw"); !errors.Is(err, ErrUnavailable) || len(dialed) != 2 {
		t.Errorf("no server answers: %v, tried %q", err, dialed)
	}
}

func TestNewDirectoryAuthChecks(t *testing.T) {
	ok := DirectoryConfig{URLs: []string{"ldaps://dc1"}, UserTemplate: "{user}@corp", BaseDN: "dc=corp", AdminGroup: "g"}
	if _, err := NewDirectoryAuth(ok); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*DirectoryConfig){
		"plain URL":      func(c *DirectoryConfig) { c.URLs = []string{"http://dc1"} },
		"no URL":         func(c *DirectoryConfig) { c.URLs = nil },
		"no base":        func(c *DirectoryConfig) { c.BaseDN = "" },
		"no group":       func(c *DirectoryConfig) { c.AdminGroup = "" },
		"no form":        func(c *DirectoryConfig) { c.UserTemplate = "" },
		"form no {user}": func(c *DirectoryConfig) { c.UserTemplate = "admin@corp" },
		"form no domain": func(c *DirectoryConfig) { c.UserTemplate = "{user}@" },
		"no bind pw":     func(c *DirectoryConfig) { c.UserTemplate, c.BindDN = "", "cn=r" },
		"missing CA":     func(c *DirectoryConfig) { c.CAFile = "/no/such/ca.pem" },
	} {
		c := ok
		change(&c)
		if _, err := NewDirectoryAuth(c); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
