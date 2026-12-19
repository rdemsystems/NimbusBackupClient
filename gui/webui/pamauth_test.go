package webui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
		p.Domains = func() map[string]string { return map[string]string{"pbstest": "pbstest.internal"} }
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
	var unusable *errHelperUnusable
	if !errors.As(err, &missing) {
		t.Errorf("a helper that is not there: %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	// A helper that is there but fails the vetting is not "no helper": the
	// sign-in is refused, never checked against the shadow file.
	vetErr := errors.New("not owned by root")
	truePath, lerr := exec.LookPath("true") // /bin/true on Linux, /usr/bin/true on macOS
	if lerr != nil {
		t.Skip("no true program")
	}
	_, err = RunAuthHelper(truePath, authproto.Request{}, func(string) error { return vetErr })
	if !errors.As(err, &unusable) || errors.As(err, &missing) || !errors.Is(err, vetErr) {
		t.Errorf("a helper that fails the vetting: %v", err)
	}
	// Nor is one that cannot start (not executable).
	noexec := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(noexec, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RunAuthHelper(noexec, authproto.Request{}, nil); !errors.As(err, &unusable) {
		t.Errorf("a helper that cannot start: %v", err)
	}
	// A helper that started but answered nothing (a crash) refuses; it is
	// not "no helper", which would fall back to the shadow file.
	for _, prog := range []string{"/bin/true", "/bin/false", "/usr/bin/true", "/usr/bin/false"} {
		if _, err := os.Stat(prog); err != nil {
			continue
		}
		if _, err := RunAuthHelper(prog, authproto.Request{}, nil); err == nil || errors.As(err, &missing) || errors.As(err, &unusable) {
			t.Errorf("%s: %v", prog, err)
		}
	}
}

// helperScript writes a shell script standing in for the helper.
func helperScript(t *testing.T, body string) string {
	t.Helper()
	if _, err := os.Stat("/bin/sh"); err != nil || runtime.GOOS == "windows" {
		t.Skip("no /bin/sh")
	}
	p := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunAuthHelperAnswers(t *testing.T) {
	var missing *errHelperMissing
	var unusable *errHelperUnusable
	for name, body := range map[string]string{
		"crash, no output": "kill -KILL $$",
		"garbage":          "cat > /dev/null; echo 'not json'",
		"oversized":        "cat > /dev/null; head -c 2000000 /dev/zero",
		"half an answer":   `cat > /dev/null; printf '{"result":"ok"'`,
	} {
		_, err := RunAuthHelper(helperScript(t, body), authproto.Request{User: "u"}, nil)
		if err == nil || errors.As(err, &missing) || errors.As(err, &unusable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	resp, err := RunAuthHelper(helperScript(t, `cat > /dev/null; echo '{"result":"refused","code":7}'`), authproto.Request{User: "u"}, nil)
	if err != nil || resp.Result != authproto.ResultRefused || resp.Code != 7 {
		t.Errorf("a refusal: %+v %v", resp, err)
	}
	// The request reaches the helper with the address in it.
	out := filepath.Join(t.TempDir(), "req.json")
	_, _ = RunAuthHelper(helperScript(t, "cat > "+out+"; echo '{\"result\":\"refused\"}'"), authproto.Request{User: "u", Password: []byte("p"), RHost: "192.0.2.7"}, nil)
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), `"rhost":"192.0.2.7"`) {
		t.Errorf("request sent: %s", b)
	}
}

// A helper that does not answer in time is stopped, with what it started.
func TestRunAuthHelperTimeout(t *testing.T) {
	old := HelperTimeout
	HelperTimeout = 300 * time.Millisecond
	defer func() { HelperTimeout = old }()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	prog := helperScript(t, "sleep 30 &\necho $! > "+pidFile+"\nwait")
	start := time.Now()
	_, err := RunAuthHelper(prog, authproto.Request{User: "u"}, nil)
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("timeout: %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
	b, _ := os.ReadFile(pidFile)
	pid := strings.TrimSpace(string(b))
	if pid == "" || runtime.GOOS != "linux" {
		return
	}
	for i := 0; i < 50; i++ {
		st, err := os.ReadFile("/proc/" + pid + "/stat")
		if err != nil || strings.Contains(string(st), ") Z ") {
			return // gone (or a zombie waiting for its reaper)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("the helper's child %s still runs after the time limit", pid)
}

func TestPAMAuthHelperUnusableRefuses(t *testing.T) {
	p, _ := fakePAM(t, authproto.Response{}, &errHelperUnusable{errors.New("not owned by root")})
	p.Shadow = writeAccountFiles(t, shadowYescrypt+"\n")
	if _, err := p.Check("alice", "Alice-test-pw1"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an unusable helper must not fall back to the shadow file: %v", err)
	}
}

func TestPAMAuthRHostAndGroups(t *testing.T) {
	p, last := fakePAM(t, authproto.Response{Result: authproto.ResultRefused, Code: 7}, nil)
	_, _ = p.CheckFrom("alice", "pw", "192.0.2.9")
	if last.RHost != "192.0.2.9" {
		t.Errorf("PAM_RHOST sent: %q", last.RHost)
	}
	// The account and password are right but nothing says who it is: no
	// groups, so not an administrator.
	p, _ = fakePAM(t, authproto.Response{Result: authproto.ResultOK, User: "alice"}, nil)
	var rf *Refusal
	if _, err := p.Check("alice", "pw"); !errors.As(err, &rf) || !strings.Contains(rf.Detail, "not known") {
		t.Errorf("UserKnown false, no group lookup: %v", err)
	}
	// A group given with its domain counts by its number, as the system
	// resolves the name given; another domain's group of the same name
	// does not.
	ok := authproto.Response{Result: authproto.ResultOK, User: "alice@pbstest.internal", UserKnown: true, UID: 1500,
		Groups: []string{"salvanza admins@pbstest.internal"}, GIDs: []uint32{1500, 1868801110}}
	resolve := func(name string) (uint32, bool) {
		if strings.EqualFold(name, `PBSTEST\Salvanza Admins`) || strings.EqualFold(name, "Salvanza Admins@pbstest.internal") {
			return 1868801110, true
		}
		return 0, false
	}
	for want, admin := range map[string]bool{`PBSTEST\Salvanza Admins`: true, "Salvanza Admins@pbstest.internal": true,
		`EVIL\Salvanza Admins`: false, "Salvanza Admins@pbstest.evil.example": false, "Salvanza Admins": true} {
		p, _ := fakePAM(t, ok, nil)
		p.Policy = AdminPolicy{Groups: []string{want}}
		p.ResolveGroup = resolve
		_, err := p.Check("alice", "pw")
		if (err == nil) != admin {
			t.Errorf("%q: %v", want, err)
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
