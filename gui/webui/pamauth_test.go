package webui

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// fakePAM is a PAMAuth whose helper answers resp (or err), and which keeps
// the last request.
func fakePAM(t *testing.T, resp authproto.Response, err error) (*PAMAuth, *authproto.Request) {
	t.Helper()
	var last authproto.Request
	p := &PAMAuth{
		Shadow:  writeAccountFiles(t, ""),
		Helper:  "/usr/libexec/salvanza/salvanza-auth-helper",
		Service: func() string { return "salvanza" },
		Run: func(_ string, req authproto.Request) (authproto.Response, error) {
			last = req
			last.Password = append([]byte(nil), req.Password...)
			return resp, err
		},
	}
	return p, &last
}

func TestPAMAuthAdmins(t *testing.T) {
	ok := func(user string, uid uint32, groups ...string) authproto.Response {
		return authproto.Response{Result: authproto.ResultOK, User: user, UserKnown: true, UID: uid, Groups: groups}
	}
	withGIDs := func(r authproto.Response, gids ...uint32) authproto.Response {
		r.GIDs = gids
		return r
	}
	cases := []struct {
		name   string
		resp   authproto.Response
		policy AdminPolicy
		sudo   string
		want   error
		canon  string
	}{
		{"root", ok("root", 0, "root"), AdminPolicy{}, "", nil, "root"},
		// The local sudo group is 27 and wheel 10 (writeAccountFiles).
		{"sudo member", withGIDs(ok("alice", 1000, "alice", "sudo"), 1000, 27), AdminPolicy{}, "", nil, "alice"},
		{"wheel member", withGIDs(ok("bob", 1001, "bob", "wheel"), 1001, 10), AdminPolicy{}, "", nil, "bob"},
		{"directory group named sudo", withGIDs(ok("mallory", 1600, "mallory", "sudo"), 1600, 1700000), AdminPolicy{}, "", ErrNotAdmin, ""},
		{"directory group named admin", withGIDs(ok("mallory@pbstest.internal", 1600, "admin"), 1700001), AdminPolicy{}, "", ErrNotAdmin, ""},
		{"not admin", ok("dave", 1003, "dave", "users"), AdminPolicy{}, "", ErrNotAdmin, ""},
		{"directory name kept", ok("alice@pbstest.internal", 1500, "domain users@pbstest.internal", "salvanza admins@pbstest.internal"),
			AdminPolicy{Groups: []string{"Salvanza Admins"}}, "", nil, "alice@pbstest.internal"},
		{"domain admins", ok(`PBSTEST\da`, 1501, `PBSTEST\domain admins`), AdminPolicy{Groups: []string{"domain admins@pbstest.internal"}}, "", nil, `PBSTEST\da`},
		{"domain user not admin", ok("du@pbstest.internal", 1502, "domain users@pbstest.internal"), AdminPolicy{Groups: []string{"domain admins"}}, "", ErrNotAdmin, ""},
		{"sudo ALL, opted in", ok("erin", 1005, "erin"), AdminPolicy{Sudo: true}, "User erin may run the following commands on h:\n    (ALL : ALL) ALL\n", nil, "erin"},
		{"sudo ALL, not opted in", ok("erin", 1005, "erin"), AdminPolicy{}, "User erin may run the following commands on h:\n    (ALL : ALL) ALL\n", ErrNotAdmin, ""},
		{"sudo some", ok("erin", 1005, "erin"), AdminPolicy{Sudo: true}, "User erin may run the following commands on h:\n    (ALL) /bin/ls\n", ErrNotAdmin, ""},
	}
	for _, c := range cases {
		p, _ := fakePAM(t, c.resp, nil)
		p.Policy = c.policy
		p.SudoList = func(string) (string, error) { return c.sudo, nil }
		got, err := p.Check("typed", "pw")
		if !errors.Is(err, c.want) || got != c.canon {
			t.Errorf("%s: %q, %v; want %q, %v", c.name, got, err, c.canon, c.want)
		}
	}
}

func TestPAMAuthRequestAndRefusals(t *testing.T) {
	p, last := fakePAM(t, authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAuth, Code: 7, Message: "Authentication failure"}, nil)
	_, err := p.Check(`  PBSTEST\alice `, "secret pw")
	var rf *Refusal
	if !errors.Is(err, ErrBadPassword) || !errors.As(err, &rf) {
		t.Fatalf("refused: %v", err)
	}
	if last.Service != "salvanza" || last.User != `PBSTEST\alice` || string(last.Password) != "secret pw" {
		t.Errorf("request: %q %q (password %d bytes)", last.Service, last.User, len(last.Password))
	}
	for _, c := range []struct {
		resp authproto.Response
		has  string
	}{
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepConversation, Code: 19, Message: "Conversation error"}, "one-time code"},
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAccount, Code: 13, Message: "User account has expired"}, "account expired"},
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAccount, Code: 12, Message: "Authentication token is no longer valid"}, "must be changed"},
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAccount, Code: 6, Message: "Permission denied"}, "ad_gpo_map_remote_interactive"},
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAuth, Code: 9, Message: "Authentication service cannot retrieve authentication info"}, "cannot reach"},
		{authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepAuth, Code: 7, Message: "Authentication failure", Notes: []string{"Your account has been locked."}}, "PAM said: Your account has been locked."},
		{authproto.Response{Result: authproto.ResultError, Step: authproto.StepStart, Code: 3, Message: "Critical error"}, "could not check"},
	} {
		p, _ := fakePAM(t, c.resp, nil)
		_, err := p.Check("alice", "pw")
		if !errors.As(err, &rf) || !strings.Contains(rf.Detail, c.has) {
			t.Errorf("%+v: %v, want a detail with %q", c.resp, err, c.has)
		}
	}
	// A helper that did not answer in time refuses; it does not fall back.
	p, _ = fakePAM(t, authproto.Response{}, errors.New("PAM did not answer within 30s"))
	if _, err := p.Check("alice", "pw"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "did not answer") {
		t.Errorf("timeout: %v", err)
	}
	// Names that are no accounts never reach PAM.
	for _, bad := range []string{"", "-x", "+x", "a:b", "a/b", "a\nb", strings.Repeat("a", 257)} {
		p, last := fakePAM(t, authproto.Response{Result: authproto.ResultOK}, nil)
		if _, err := p.Check(bad, "pw"); !errors.Is(err, ErrBadPassword) || last.User != "" {
			t.Errorf("%q: %v (sent %q)", bad, err, last.User)
		}
	}
	p, last = fakePAM(t, authproto.Response{Result: authproto.ResultOK}, nil)
	if _, err := p.Check("alice", "a\x00b"); !errors.Is(err, ErrBadPassword) || last.User != "" {
		t.Errorf("NUL in the password: %v", err)
	}
}

func TestPAMAuthFallsBackToShadow(t *testing.T) {
	shadow := shadowYescrypt + "\n"
	for _, c := range []struct {
		name    string
		service string
		resp    authproto.Response
		err     error
	}{
		{"no PAM file", "", authproto.Response{}, nil},
		{"no helper", "salvanza", authproto.Response{}, &errHelperMissing{os.ErrNotExist}},
		{"no libpam", "salvanza", authproto.Response{Result: authproto.ResultUnavailable, Message: "libpam.so.0 cannot be loaded"}, nil},
	} {
		p, _ := fakePAM(t, c.resp, c.err)
		p.Shadow = writeAccountFiles(t, shadow)
		svc := c.service
		p.Service = func() string { return svc }
		var notes []string
		p.Debug = func(s string) { notes = append(notes, s) }
		if got, err := p.Check("alice", "Alice-test-pw1"); err != nil || got != "alice" {
			t.Errorf("%s: %q, %v", c.name, got, err)
		}
		if _, err := p.Check("alice", "wrong"); !errors.Is(err, ErrBadPassword) {
			t.Errorf("%s, wrong password: %v", c.name, err)
		}
		if len(notes) != 1 || !strings.Contains(notes[0], "/etc/shadow") {
			t.Errorf("%s: the service log notes the fallback once: %q", c.name, notes)
		}
	}
}

func TestPAMAuthGroupsFallback(t *testing.T) {
	// The helper checked the password but could not list the groups: id and
	// getent are asked instead.
	p, _ := fakePAM(t, authproto.Response{Result: authproto.ResultOK, User: "alice", GroupsError: "getgrouplist failed"}, nil)
	p.Policy = AdminPolicy{Groups: []string{"domain admins"}}
	p.Groups = func(account string) (string, uint32, []string, []uint32, error) {
		return "alice@pbstest.internal", 1500, []string{"domain admins@pbstest.internal"}, []uint32{1500, 1512}, nil
	}
	if got, err := p.Check("alice", "pw"); err != nil || got != "alice@pbstest.internal" {
		t.Errorf("groups fallback: %q, %v", got, err)
	}
	p.Policy = AdminPolicy{}
	p.Groups = func(account string) (string, uint32, []string, []uint32, error) {
		return "bob", 1001, []string{"bob", "wheel"}, []uint32{1001, 10}, nil
	}
	if got, err := p.Check("bob", "pw"); err != nil || got != "bob" {
		t.Errorf("groups fallback, local wheel: %q, %v", got, err)
	}
	p.Groups = func(string) (string, uint32, []string, []uint32, error) {
		return "", 0, nil, nil, errors.New("no getent")
	}
	var rf *Refusal
	if _, err := p.Check("alice", "pw"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "not known") {
		t.Errorf("no groups at all: %v", err)
	}
}

func TestShadowExtraGroupsAndSudo(t *testing.T) {
	shadow := shadowRounds + "\n"
	u := writeAccountFiles(t, shadow)
	if _, err := u.Check("dave", "Dave-test-pw4"); !errors.Is(err, ErrNotAdmin) {
		t.Fatalf("dave is in users only: %v", err)
	}
	u.Policy = AdminPolicy{Groups: []string{"users"}}
	if got, err := u.Check("dave", "Dave-test-pw4"); err != nil || got != "dave" {
		t.Errorf("users set as an administrator group: %q, %v", got, err)
	}
	u.Policy = AdminPolicy{Sudo: true}
	u.SudoList = func(a string) (string, error) {
		return "User " + a + " may run the following commands on h:\n    (ALL) NOPASSWD: ALL\n", nil
	}
	if _, err := u.Check("dave", "Dave-test-pw4"); err != nil {
		t.Errorf("sudo ALL: %v", err)
	}
	if note := u.AccountNote("nobody"); note != "" {
		t.Errorf("unknown account note %q", note)
	}
}

func TestLookupGroups(t *testing.T) {
	run := func(name string, args ...string) (string, error) {
		switch name + " " + strings.Join(args, " ") {
		case "getent passwd -- alice":
			return "alice@pbstest.internal:*:1500:1500:Alice:/home/alice:/bin/bash\n", nil
		case "id -G -- alice@pbstest.internal":
			return "1500 1501 9999\n", nil
		case "getent group 1500":
			return "domain users@pbstest.internal:*:1500:\n", nil
		case "getent group 1501":
			return "salvanza admins@pbstest.internal:*:1501:alice\n", nil
		}
		return "", errors.New("exit status 2")
	}
	name, uid, groups, gids, err := LookupGroups(run, "alice")
	if err != nil || name != "alice@pbstest.internal" || uid != 1500 || len(groups) != 2 || groups[1] != "salvanza admins@pbstest.internal" ||
		len(gids) != 3 || gids[2] != 9999 {
		t.Errorf("LookupGroups: %q %d %q %v %v", name, uid, groups, gids, err)
	}
	if _, _, _, _, err := LookupGroups(run, "nobody"); err == nil {
		t.Error("an unknown account has no groups")
	}
	if _, _, _, _, err := LookupGroups(func(string, ...string) (string, error) {
		return "root:x:0:0::/root:/bin/sh\n", nil
	}, "0"); err == nil {
		t.Error("an all-digit name is looked up as a uid")
	}
}

func TestRunAuthHelperMissing(t *testing.T) {
	_, err := RunAuthHelper(filepath.Join(t.TempDir(), "no-helper"), authproto.Request{Service: "s", User: "u", Password: []byte("p")}, nil)
	var missing *errHelperMissing
	if !errors.As(err, &missing) {
		t.Errorf("a helper that is not there: %v", err)
	}
	vetErr := errors.New("not owned by root")
	_, err = RunAuthHelper("/bin/true", authproto.Request{}, func(string) error { return vetErr })
	if !errors.As(err, &missing) || !errors.Is(err, vetErr) {
		t.Errorf("a helper that fails the vetting: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// A helper that started but answered nothing (a crash) refuses; it is
	// not "no helper", which would fall back to the shadow file.
	for _, prog := range []string{"/bin/true", "/bin/false"} {
		if _, err := os.Stat(prog); err != nil {
			continue
		}
		if _, err := RunAuthHelper(prog, authproto.Request{}, nil); err == nil || errors.As(err, &missing) {
			t.Errorf("%s: %v", prog, err)
		}
	}
}

func TestLocalAdminGIDs(t *testing.T) {
	u := writeAccountFiles(t, "")
	got, err := LocalAdminGIDs(u.Group)
	if err != nil || len(got) != 2 || !got[27] || !got[10] {
		t.Errorf("LocalAdminGIDs: %v %v", got, err)
	}
}
