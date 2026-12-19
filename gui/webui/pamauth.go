package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// PAMAuth is the sign-in of a Linux computer: the account and password are
// checked by PAM (/etc/pam.d/salvanza, the distribution's own rules: local
// accounts, sssd, winbind, LDAP, lockouts, expiry, access rules) through the
// helper program salvanza-auth-helper, and the account's groups come from
// the system's account lookup (NSS), so directory groups count. Where PAM
// cannot be used (no helper, no libpam, no PAM service file) the check falls
// back to Shadow, the account files themselves.
type PAMAuth struct {
	Shadow UnixAccounts
	Policy AdminPolicy
	// Helper is the helper program's path.
	Helper string
	// Service is the PAM service to check with ("" when there is none, which
	// falls back to Shadow).
	Service func() string
	// Run runs the helper for one check (RunAuthHelper).
	Run func(path string, req authproto.Request) (authproto.Response, error)
	// Groups lists an account's groups and gives its own name another way
	// (id and getent), when the helper could not.
	Groups func(account string) (name string, uid uint32, groups []string, gids []uint32, err error)
	// SudoList runs sudo -l -U (Policy.Sudo).
	SudoList func(account string) (string, error)
	// ResolveGroup gives the number of the group the system knows by name
	// (getent group), so an extra group given with its domain is matched
	// exactly, by number, whatever form the system names it in.
	ResolveGroup func(name string) (uint32, bool)
	// Domains gives the short and DNS names of the domains the computer
	// knows (AdminPolicy.Domains), nil when it knows none.
	Domains func() map[string]string
	// Debug writes to the service log (nil: nowhere).
	Debug func(string)

	noteMu   sync.Mutex
	lastNote string
}

// RefusalFloor is the least time a refused sign-in takes (Options.
// RefusalFloor), as on macOS: pam_unix waits about 2 seconds after a wrong
// password, and sssd or a directory may take longer, while a right password
// of an account that is not an administrator, or an unknown local account on
// Windows, would come back at once.
const RefusalFloor = 3 * time.Second

// HelperTimeout is how long one PAM check may take (a directory that does
// not answer): short, as a check holds one of the service's two check
// slots.
var HelperTimeout = 10 * time.Second

// Mode is "system".
func (p *PAMAuth) Mode() string { return "system" }

// errHelperMissing: the helper is not there or cannot be run here; the
// check falls back to the account files.
type errHelperMissing struct{ err error }

func (e *errHelperMissing) Error() string { return "the PAM helper is not installed: " + e.err.Error() }
func (e *errHelperMissing) Unwrap() error { return e.err }

// errHelperUnusable: the helper is there but must not or cannot be run (it
// fails the ownership check, or does not start). Signing in is refused
// rather than checked against /etc/shadow, which would skip PAM's rules.
type errHelperUnusable struct{ err error }

func (e *errHelperUnusable) Error() string { return "the PAM helper cannot be used: " + e.err.Error() }
func (e *errHelperUnusable) Unwrap() error { return e.err }

// Check verifies account and password, then that the account is an
// administrator. It returns the account's own name as the system knows it
// (sssd may name alice "alice@corp.example").
func (p *PAMAuth) Check(account, password string) (string, error) {
	return p.CheckFrom(account, password, "")
}

// CheckFrom is Check for a sign-in from the address ip, which PAM is told
// (PAM_RHOST).
func (p *PAMAuth) CheckFrom(account, password, ip string) (string, error) {
	account = strings.TrimSpace(account)
	if !validPAMName(account) {
		return "", refuse(ErrBadPassword, "account name not valid")
	}
	if password == "" || strings.ContainsRune(password, 0) {
		return "", refuse(ErrBadPassword, "empty password or one with a NUL")
	}
	service := ""
	if p.Service != nil {
		service = p.Service()
	}
	if service == "" {
		p.note("Web interface: no PAM service file (/etc/pam.d/salvanza): sign-in is checked against /etc/shadow, so directory accounts cannot sign in")
		return p.Shadow.Check(account, password)
	}
	pw := []byte(password)
	defer wipeBytes(pw)
	resp, err := p.Run(p.Helper, authproto.Request{Service: service, User: account, Password: pw, RHost: ip})
	var missing *errHelperMissing
	var unusable *errHelperUnusable
	switch {
	case errors.As(err, &missing):
		p.note("Web interface: " + missing.Error() + ": sign-in is checked against /etc/shadow, so directory accounts cannot sign in")
		return p.Shadow.Check(account, password)
	case errors.As(err, &unusable):
		p.note("Web interface: " + unusable.Error() + ": nobody can sign in until it is fixed (reinstall the package)")
		return "", &UnavailableError{Reason: "Signing in cannot be checked on this computer now: see the service's log.", Detail: unusable.Error()}
	case err != nil:
		return "", refuse(ErrBadPassword, "PAM check failed: "+err.Error())
	}
	switch resp.Result {
	case authproto.ResultUnavailable:
		p.note("Web interface: PAM cannot be used here (" + resp.Message + "): sign-in is checked against /etc/shadow, so directory accounts cannot sign in")
		return p.Shadow.Check(account, password)
	case authproto.ResultOK:
	case authproto.ResultRefused:
		return "", refuse(ErrBadPassword, p.refusalDetail(account, resp))
	default:
		return "", refuse(ErrBadPassword, fmt.Sprintf("PAM could not check the sign-in (step %s, code %d: %s)", resp.Step, resp.Code, resp.Message))
	}
	p.note("Web interface: sign-in is checked by PAM (service " + service + ")")
	name, uid, groups, gids := resp.User, resp.UID, resp.Groups, resp.GIDs
	if !resp.UserKnown || resp.GroupsError != "" {
		if p.Groups == nil {
			return "", refuse(ErrBadPassword, "password accepted, "+errAdminUnknown.Error()+": "+resp.GroupsError)
		}
		n, u, g, ids, gerr := p.Groups(firstNonEmpty(resp.User, account))
		if gerr != nil {
			return "", refuse(ErrBadPassword, "password accepted, "+errAdminUnknown.Error()+": "+joinErr(resp.GroupsError, gerr.Error()))
		}
		name, uid, groups, gids = n, u, g, ids
	}
	if name == "" {
		name = account
	}
	if uid == 0 {
		return name, nil
	}
	// sudo, wheel and admin by their numbers in /etc/group: a directory
	// group may have one of those names.
	local, err := LocalAdminGIDs(p.Shadow.Group)
	if err != nil {
		return "", &UnavailableError{Reason: "cannot read the group list: " + err.Error()}
	}
	for _, g := range gids {
		if local[g] {
			return name, nil
		}
	}
	if p.extraAdmin(groups, gids) {
		return name, nil
	}
	if p.Policy.Sudo && sudoAdmin(p.SudoList, name) {
		return name, nil
	}
	return "", ErrNotAdmin
}

// extraAdmin: one of the account's groups is one of the policy's. A group
// given without a domain matches by name in any domain; one given with its
// domain matches by name only in that same domain (or its other name, as
// the system says), or by number when the system resolves the name given
// (getent group 'CORP\Salvanza Admins') to a group the account is in.
func (p *PAMAuth) extraAdmin(groups []string, gids []uint32) bool {
	if len(p.Policy.Groups) == 0 {
		return false
	}
	pol := p.Policy
	qualified := false
	for _, g := range pol.Groups {
		if _, d := splitGroupName(g); d != "" {
			qualified = true
		}
	}
	if qualified && p.Domains != nil {
		pol.Domains = p.Domains()
	}
	if ok, _ := pol.ExtraAdmin(groups); ok {
		return true
	}
	if !qualified || p.ResolveGroup == nil {
		return false
	}
	have := map[uint32]bool{}
	for _, g := range gids {
		have[g] = true
	}
	for _, want := range pol.Groups {
		for _, form := range pol.QualifiedForms(want) {
			if gid, ok := p.ResolveGroup(form); ok && have[gid] {
				return true
			}
		}
	}
	return false
}

// refusalDetail is the access log's reason for a refusal by PAM.
func (p *PAMAuth) refusalDetail(account string, r authproto.Response) string {
	what := fmt.Sprintf("%s (PAM code %d)", r.Message, r.Code)
	if len(r.Notes) > 0 {
		what += "; PAM said: " + strings.Join(r.Notes, " / ")
	}
	switch r.Step {
	case authproto.StepConversation:
		return "PAM asked for more than a password (a one-time code or a new password), which the web sign-in cannot answer: " + what
	case authproto.StepAccount:
		switch r.Code {
		case pamNewAuthtokReqd:
			return "password accepted, but the password has expired or must be changed: change it on the computer first: " + what
		case pamAcctExpired:
			return "password accepted, account expired: " + what
		case pamPermDenied:
			return "password accepted, account refused by PAM's access rules (pam_access, or sssd's GPO access control until salvanza is mapped, as ad_gpo_map_remote_interactive = +salvanza: see the manual): " + what
		}
		if why := p.Shadow.AccountNote(account); why != "" {
			return "password accepted, account refused by PAM (" + why + "): " + what
		}
		return "password accepted, account refused by PAM (locked, expired or not permitted here): " + what
	case authproto.StepStart:
		return "PAM did not start: " + what
	}
	switch r.Code {
	case pamUserUnknown:
		return "account not known: " + what
	case pamAuthinfoUnavail:
		return "PAM cannot reach the account's directory: " + what
	case pamMaxtries:
		return "too many attempts (PAM lockout): " + what
	case pamPermDenied:
		return "refused by PAM (the account may be locked or disabled): " + what
	}
	if why := p.Shadow.AccountNote(account); why != "" {
		// In brackets: "without a password: X" would read to the access
		// log's filter as a password X and be removed.
		return "refused by PAM (" + why + "): " + what
	}
	return "incorrect account name or password, or the account is locked: " + what
}

// Linux-PAM's return codes the access log names (security/_pam_types.h).
const (
	pamPermDenied      = 6
	pamAuthinfoUnavail = 9
	pamUserUnknown     = 10
	pamMaxtries        = 11
	pamNewAuthtokReqd  = 12
	pamAcctExpired     = 13
)

// note writes a change of how sign-in is checked to the service log, once
// until it changes.
func (p *PAMAuth) note(s string) {
	p.noteMu.Lock()
	changed := p.lastNote != s
	p.lastNote = s
	p.noteMu.Unlock()
	if changed && p.Debug != nil {
		p.Debug(s)
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func joinErr(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// validPAMName refuses names that cannot be accounts: empty, longer than
// 256 bytes, control characters, colons and slashes, and a leading - or +
// (options and NIS lines). Spaces, @ and \ are allowed: alice@corp.example
// and CORP\alice are names sssd and winbind understand.
func validPAMName(s string) bool {
	if s == "" || len(s) > 256 || strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ':' || r == '/' {
			return false
		}
	}
	return true
}

// RunAuthHelper runs the helper at path for one check: the request on its
// standard input (wiped after), the answer on its standard output, at most
// HelperTimeout, after which the helper and whatever it started are
// stopped. check, when given, vets the program first (owned by root, not
// writable by others). A helper that is not there gives an
// *errHelperMissing (the service falls back to the account files); one
// that fails the vetting or cannot start, an *errHelperUnusable.
func RunAuthHelper(path string, req authproto.Request, check func(string) error) (authproto.Response, error) {
	var resp authproto.Response
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- the service's own helper path (helperPath), only looked at
		return resp, &errHelperMissing{err}
	}
	if check != nil {
		if err := check(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return resp, &errHelperMissing{err}
			}
			return resp, &errHelperUnusable{err}
		}
	}
	in, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	defer wipeBytes(in)
	ctx, cancel := context.WithTimeout(context.Background(), HelperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path) // #nosec G204 G702 -- the service's own helper, vetted above (root owned, not writable by others); no arguments, the request goes on stdin
	// LANG=C: PAM's messages in English, as the access log is.
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stdin = bytes.NewReader(in)
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: 1 << 20}
	// A process a PAM module started may keep the output open: stop
	// waiting for it soon after the helper itself has gone. On a timeout
	// the helper's whole process group is stopped, not the helper alone.
	cmd.WaitDelay = 2 * time.Second
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return resp, &errHelperMissing{err}
		}
		return resp, &errHelperUnusable{err}
	}
	err = cmd.Wait()
	if ctx.Err() == context.DeadlineExceeded {
		return resp, fmt.Errorf("PAM did not answer within %s", HelperTimeout)
	}
	if err != nil && out.Len() == 0 {
		// The helper started but gave no answer (a crash in a PAM module
		// or the loader, a panic): refused, never the shadow file, which
		// would skip PAM's own rules.
		return resp, fmt.Errorf("the PAM helper stopped without an answer: %v", err)
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		return resp, fmt.Errorf("the PAM helper's answer cannot be read: %v", err)
	}
	return resp, nil
}

type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(b []byte) (int, error) {
	if len(b) > l.n {
		return 0, errors.New("answer too long")
	}
	l.n -= len(b)
	return l.w.Write(b)
}

// LookupGroups lists account's groups through the system's commands (id
// and getent, which go through NSS as the helper does), when the helper
// could not: its own name, uid, group names and group numbers.
func LookupGroups(run func(name string, args ...string) (string, error), account string) (string, uint32, []string, []uint32, error) {
	if _, err := strconv.ParseUint(account, 10, 64); err == nil {
		// getent takes an all-digit key as a uid, which could be another
		// account.
		return "", 0, nil, nil, errors.New("an all-digit account name cannot be looked up")
	}
	pw, err := run("getent", "passwd", "--", account)
	if err != nil {
		return "", 0, nil, nil, fmt.Errorf("getent passwd: %v", err)
	}
	f := strings.Split(strings.TrimSpace(firstLine(pw)), ":")
	if len(f) < 4 || f[0] == "" {
		return "", 0, nil, nil, errors.New("getent passwd: no entry")
	}
	uid, err := strconv.ParseUint(f[2], 10, 32)
	if err != nil {
		return "", 0, nil, nil, errors.New("getent passwd: no uid")
	}
	ids, err := run("id", "-G", "--", f[0])
	if err != nil {
		return "", 0, nil, nil, fmt.Errorf("id -G: %v", err)
	}
	var groups []string
	var gids []uint32
	for i, g := range strings.Fields(ids) {
		if i >= 256 {
			break
		}
		n, err := strconv.ParseUint(g, 10, 32)
		if err != nil {
			continue
		}
		gids = append(gids, uint32(n))
		line, err := run("getent", "group", g)
		if err != nil {
			continue
		}
		if name, _, ok := strings.Cut(firstLine(line), ":"); ok && name != "" {
			groups = append(groups, name)
		}
	}
	return f[0], uint32(uid), groups, gids, nil
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// RunCommand runs a system command with a time limit, LC_ALL=C, and
// returns its standard output.
func RunCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return RunCommandContext(ctx, name, args...)
}

// RunCommandContext is RunCommand ended by ctx instead.
func RunCommandContext(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 G702 -- fixed commands (id, getent, sudo), no shell; the account name is one argument after --
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: 1 << 20}
	err := cmd.Run()
	return out.String(), err
}

// SudoList runs sudo -n -l -U account (the service is root, so it may ask
// for anyone), for AdminPolicy.Sudo.
func SudoList(account string) (string, error) {
	return RunCommand("sudo", "-n", "-l", "-U", account)
}
