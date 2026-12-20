package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"pbscommon"
)

// Logins for network shares (Preferences > Network Shares).
//
// On Windows the backups run in the background service, as SYSTEM, which
// reaches another computer's share as this computer's own account. In a
// workgroup that account is all but anonymous, so a folder on \\server\share
// that needs a user name and password could not be backed up at all once the
// backups moved into the service (found 2026-11-06; when the app ran them, it
// read the share as the signed-in user). A login is saved per server, as
// Windows allows one user name per server for each logon session anyway, and
// the service connects to a share with it before it reads it (the same as
// net use), and lets go when it is done.
//
// The password is sealed in config.json like the PBS secrets
// (config_secrets.go), never goes to the window (sanitized), and changes only
// through SetShareLogin and DeleteShareLogin, so a settings save from the
// window, which does not hold it, cannot lose it.

// useShareLogins: only the service connects with a saved login. The app reads
// shares as the signed-in user, who has their own connections to the server;
// connecting there under another user name would clash with them (Windows
// takes one per server and logon session). A variable, as are the two
// functions below, so tests can stand in for Windows.
var (
	useShareLogins   = serviceBuild
	shareConnect     = connectShare
	shareDisconnect  = disconnectShare
	shareOpenable    = openableDir
	privateMountNote = pbscommon.PrivateMountNote
)

// ShareLogin is the user name and password for one file server's shares.
type ShareLogin struct {
	Server   string `json:"server"` // as in \\server\share
	Username string `json:"username"`
	Password string `json:"password,omitempty"`
	// PasswordSet says a password is stored, in the copies the window gets
	// (which never hold the password itself).
	PasswordSet bool `json:"password_set,omitempty"`
}

// shareKey is the map key of a server's login: servers are named without
// regard to case, in ASCII only (Unicode case folding would make the Kelvin
// sign match k; validShareServer refuses such names).
func shareKey(server string) string { return lowerASCII(strings.TrimSpace(server)) }

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// validShareServer reports whether server is a plain server name: ASCII
// letters, digits, '-', '_' and '.', as a host name, a NetBIOS name or an
// IPv4 address is written. Anything else (other characters, an IPv6 literal
// or a name in another script) is not taken for a share login.
func validShareServer(server string) bool {
	if server == "" || server == "." || server == ".." || len(server) > 253 {
		return false
	}
	for i := 0; i < len(server); i++ {
		if !shareServerByte(server[i]) {
			return false
		}
	}
	return true
}

// shareServerByte: an ASCII letter, a digit, '-', '_' or '.'.
func shareServerByte(c byte) bool {
	return isASCIILetter(c) || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
}

// shareLoginsMu guards the ShareLogins field of the App's settings. The map
// itself is never changed once in use: a change makes a new map and puts it
// in place under the lock (copy on write), so a reader holding the map it got
// can read it while the logins change.
var shareLoginsMu sync.Mutex

// shareSaveMu is held by a change of the saved logins from the change through
// the saving of the settings, and by SaveConfig from its reading of the logins
// through putting the new settings in place: a login saved or removed meanwhile
// is neither lost nor brought back by the other's copy.
var shareSaveMu sync.Mutex

// swapConfig puts settings read again from disk in place of a.config, as
// ReloadConfig does: under shareSaveMu, so a login being saved is on disk
// before the settings are read again (otherwise its save would write the
// copy read without it, and lose it), and under shareLoginsMu, which
// a.shareLogins reads a.config under. Taken in that order, as everywhere;
// the caller holds neither.
func (a *App) swapConfig(load func() *Config) *Config {
	shareSaveMu.Lock()
	defer shareSaveMu.Unlock()
	c := load()
	shareLoginsMu.Lock()
	a.config = c
	shareLoginsMu.Unlock()
	return c
}

// configNow is a.config as it is now, read under shareLoginsMu, which
// swapConfig puts a new one in place under: for a reader that may run while
// the settings are read again (the web page's calls).
func (a *App) configNow() *Config {
	shareLoginsMu.Lock()
	defer shareLoginsMu.Unlock()
	return a.config
}

// shareLogins is the saved logins map in use (never to be changed).
func (a *App) shareLogins() map[string]*ShareLogin {
	shareLoginsMu.Lock()
	defer shareLoginsMu.Unlock()
	if a.config == nil {
		return nil
	}
	return a.config.ShareLogins
}

// changeShareLogins puts a changed copy of the saved logins in place: change
// gets the copy (never nil) and changes it.
func (a *App) changeShareLogins(change func(m map[string]*ShareLogin)) {
	shareLoginsMu.Lock()
	defer shareLoginsMu.Unlock()
	m := copyShareLogins(a.config.ShareLogins)
	if m == nil {
		m = map[string]*ShareLogin{}
	}
	change(m)
	a.config.ShareLogins = m
}

// splitShare parses a UNC path into its server and its share root
// (\\server\share). It reports false for anything else, the long form
// \\?\UNC\server\share\... included as a share.
func splitShare(path string) (server, root string, ok bool) {
	p := strings.ReplaceAll(path, "/", `\`)
	switch {
	case strings.HasPrefix(strings.ToUpper(p), `\\?\UNC\`):
		p = `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`), strings.HasPrefix(p, `\\.\`):
		return "", "", false
	case !strings.HasPrefix(p, `\\`):
		return "", "", false
	}
	parts := strings.SplitN(p[2:], `\`, 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], `\\` + parts[0] + `\` + parts[1], true
}

// driveExists reports whether drive ("Z:") exists for this program.
func driveExists(drive string) bool {
	_, err := os.Stat(drive + `\`)
	return err == nil || !os.IsNotExist(err)
}

// resolveMappedDrives is dirs with each folder on a drive letter mapped to a
// share as the share's own path (resolveMappedDrive; Windows, in the user's
// program). The others are left as they are.
func resolveMappedDrives(dirs []string) []string {
	if len(dirs) == 0 {
		return dirs
	}
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = resolveMappedDrive(d)
		if out[i] != d {
			writeDebugLog(fmt.Sprintf("Folder %s is on a mapped drive: kept as %s", d, out[i]))
		}
	}
	return out
}

// sanitizedShareLogins is logins without their passwords, for the window.
func sanitizedShareLogins(logins map[string]*ShareLogin) map[string]*ShareLogin {
	if logins == nil {
		return nil
	}
	out := make(map[string]*ShareLogin, len(logins))
	for k, l := range logins {
		if l == nil {
			continue
		}
		// The app's copy (from the service) has no password, only the mark.
		out[k] = &ShareLogin{Server: l.Server, Username: l.Username, PasswordSet: l.Password != "" || l.PasswordSet}
	}
	return out
}

// copyShareLogins is a deep copy of logins.
func copyShareLogins(logins map[string]*ShareLogin) map[string]*ShareLogin {
	if logins == nil {
		return nil
	}
	out := make(map[string]*ShareLogin, len(logins))
	for k, l := range logins {
		if l == nil {
			continue
		}
		c := *l
		out[k] = &c
	}
	return out
}

// ListShareLogins is the saved logins, without their passwords, sorted by
// server.
func (a *App) ListShareLogins() []ShareLogin {
	var list []ShareLogin
	if a.config == nil {
		return list
	}
	for _, l := range sanitizedShareLogins(a.shareLogins()) {
		list = append(list, *l)
	}
	sort.Slice(list, func(i, j int) bool { return shareKey(list[i].Server) < shareKey(list[j].Server) })
	return list
}

// SetShareLogin saves the login for server, after trying it on testPath (a
// folder on one of its shares) when one is given, so a wrong password is
// found while the user is there and not at the next backup. An empty
// password keeps the stored one (the window never has it).
func (a *App) SetShareLogin(server, username, password, testPath string) error {
	if a.delegated() {
		return a.serviceCall("SetShareLogin", server, username, password, testPath)
	}
	if !useShareLogins {
		return fmt.Errorf("network share logins are for the background service, which runs the backups; without it, backups read shares as you")
	}
	server = strings.TrimSpace(server)
	server = strings.TrimLeft(server, `\/`)
	if server == "" || strings.ContainsAny(server, `\/`) {
		return fmt.Errorf("give the server's name, as in \\\\server\\share")
	}
	if !validShareServer(server) {
		return fmt.Errorf("%q is not a server name this program takes: use letters A to Z, digits, '-', '_' and '.'", server)
	}
	username = strings.TrimSpace(username)
	if username == "" {
		return fmt.Errorf("a user name is needed for %s", server)
	}
	key := shareKey(server)
	if password == "" {
		if old := a.shareLogins()[key]; old != nil {
			password = old.Password
		}
	}
	if password == "" {
		return fmt.Errorf("a password is needed for %s", server)
	}
	login := &ShareLogin{Server: server, Username: username, Password: password}
	if testPath != "" {
		if s, _, ok := splitShare(testPath); !ok || shareKey(s) != key {
			return fmt.Errorf("%s is not on \\\\%s", testPath, server)
		}
		if err := tryShareLogin(login, testPath); err != nil {
			return err
		}
	}
	shareSaveMu.Lock()
	defer shareSaveMu.Unlock()
	a.changeShareLogins(func(m map[string]*ShareLogin) { m[key] = login })
	if err := a.config.Save(); err != nil {
		return fmt.Errorf("failed to save the login for %s: %w", server, err)
	}
	writeDebugLog(fmt.Sprintf("Network share login saved for \\\\%s (user %s)", server, username))
	return nil
}

// DeleteShareLogin removes the saved login for server.
func (a *App) DeleteShareLogin(server string) error {
	if a.delegated() {
		return a.serviceCall("DeleteShareLogin", server)
	}
	key := shareKey(strings.TrimLeft(server, `\/`))
	shareSaveMu.Lock()
	defer shareSaveMu.Unlock()
	if a.shareLogins()[key] == nil {
		return fmt.Errorf("no login is saved for %s", server)
	}
	a.changeShareLogins(func(m map[string]*ShareLogin) { delete(m, key) })
	if err := a.config.Save(); err != nil {
		return fmt.Errorf("failed to remove the login for %s: %w", server, err)
	}
	writeDebugLog(fmt.Sprintf("Network share login removed for \\\\%s", server))
	return nil
}

// ShareAccess is whether the backups can read one folder on a share.
type ShareAccess struct {
	Path      string `json:"path"`
	Server    string `json:"server"`
	OK        bool   `json:"ok"`
	HasLogin  bool   `json:"has_login"`
	NeedLogin bool   `json:"need_login"` // refused for want of a login
	Error     string `json:"error,omitempty"`
}

// CheckShareAccess tries each folder of paths that is on a share, as the
// backups would: with the server's saved login if there is one. The window
// asks before it saves a Backup Set or starts a backup, and asks for a login
// where one is needed. Folders not on a share are left out.
func (a *App) CheckShareAccess(paths []string) ([]ShareAccess, error) {
	return a.checkShareAccessFor(appActor, paths)
}

// checkShareAccessFor is CheckShareAccess for who. From the web page a
// folder on a share whose server has no saved login is reported as needing
// one, without trying it: the service would reach that server as the
// computer's own account.
func (a *App) checkShareAccessFor(who actor, paths []string) ([]ShareAccess, error) {
	if who.Web {
		var out []ShareAccess
		var rest []string
		// A drive letter mapped to a share is held to the rule as that
		// share, before anything tries it.
		for _, p := range resolveMappedDrives(paths) {
			if server, _, ok := splitShare(p); ok && a.savedShareLogin(server) == nil {
				out = append(out, ShareAccess{Path: p, Server: server, NeedLogin: true,
					Error: fmt.Sprintf("no network share login is saved for \\\\%s: %v", server, errWebShare)})
				continue
			}
			rest = append(rest, p)
		}
		more, err := a.checkShareAccessFor(appActor, rest)
		return append(out, more...), err
	}
	// A folder on a mapped drive letter is checked as the share it is on,
	// as the set will keep it (resolveMappedDrives; only the user's own
	// program sees the letter).
	paths = resolveMappedDrives(paths)
	if a.delegated() {
		var out []ShareAccess
		err := a.apiClient.Call("CheckShareAccess", &out, paths)
		return out, err
	}
	var out []ShareAccess
	for _, p := range paths {
		server, _, ok := splitShare(p)
		if !ok {
			// A folder on a share the Linux desktop mounted for one user
			// (gvfs), which the program running the backups cannot enter.
			if note := privateMountNote(p); note != "" && shareOpenable(p) != nil {
				out = append(out, ShareAccess{Path: p, Error: note})
			}
			continue
		}
		r := ShareAccess{Path: p, Server: server}
		var login *ShareLogin
		if useShareLogins {
			login = a.shareLogins()[shareKey(server)]
		}
		r.HasLogin = login != nil
		var err error
		if login != nil {
			err = tryShareLogin(login, p)
		} else {
			err = shareOpenable(p)
		}
		if err == nil {
			r.OK = true
		} else {
			r.Error = err.Error()
			// Only the service can use a login; here the share is read as
			// the user, who simply has no access.
			r.NeedLogin = useShareLogins && isLoginRefusal(err)
		}
		out = append(out, r)
	}
	return out, nil
}

// shareConn is one share connection in use: how many runs use it, so one
// run ending does not cut off another reading the same share, and the login
// it was made with. The network calls (connect, let go) are made outside
// shareUseMu, so a slow or switched off server holds up only those waiting
// for that share, never the others: ready is closed once the connection is
// made or has failed (err), closing while it is being let go.
type shareConn struct {
	users   int
	as      ShareLogin
	ready   chan struct{}
	err     error
	closing chan struct{}
}

var (
	shareUseMu sync.Mutex
	shareConns = map[string]*shareConn{} // share root, lower case
	// shareDropping are the servers (lower case) whose connections are being
	// dropped for another user name (connectShareConn); closed when done.
	shareDropping = map[string]chan struct{}{}
	// shareConflict and shareDropServer stand in for Windows in tests:
	// whether a connect failed because this session is connected to the
	// server under another user name, and dropping the session's
	// connections to the server.
	shareConflict   = isShareCredentialConflict
	shareDropServer = disconnectServer
)

// shareUsers is how many runs use the share root (tests).
func shareUsers(root string) int {
	shareUseMu.Lock()
	defer shareUseMu.Unlock()
	if c := shareConns[strings.ToLower(root)]; c != nil && c.closing == nil {
		return c.users
	}
	return 0
}

// connectShares connects to the share of each path in paths that has a
// saved login, for a backup, and returns the function that lets them go
// again. A share without a login is left to the account the program runs
// as. A login that fails is in failed, by share root in lower case; the
// folders on that share then fail on their own, and the others go on.
func connectShares(logins map[string]*ShareLogin, paths []string) (release func(), failed map[string]error) {
	failed = map[string]error{}
	if !useShareLogins {
		return func() {}, failed
	}
	var held []string
	release = func() {
		for _, root := range held {
			releaseShare(root)
		}
		held = nil
	}
	seen := map[string]bool{}
	for _, p := range paths {
		server, root, ok := splitShare(p)
		if !ok || seen[strings.ToLower(root)] {
			continue
		}
		seen[strings.ToLower(root)] = true
		login := logins[shareKey(server)]
		if login == nil {
			continue
		}
		if err := acquireShare(context.Background(), root, login, false); err != nil {
			failed[strings.ToLower(root)] = fmt.Errorf("connecting to %s as %s: %w", root, login.Username, err)
			continue
		}
		held = append(held, root)
	}
	return release, failed
}

// savedShareLogin is a copy of the saved login for server (compared as
// written, capitals aside), or nil: none is saved, or this is not the service,
// which alone connects with one.
func (a *App) savedShareLogin(server string) *ShareLogin {
	if !useShareLogins || !validShareServer(server) {
		return nil
	}
	l := a.shareLogins()[shareKey(server)]
	if l == nil || l.Password == "" || shareKey(l.Server) != shareKey(server) {
		return nil
	}
	c := *l
	return &c
}

// shareLoginUser is webShareLogin (actor.go) for a: the user name of the
// saved login for server.
func (a *App) shareLoginUser(server string) (string, bool) {
	if l := a.savedShareLogin(server); l != nil {
		return l.Username, true
	}
	return "", false
}

// holdShares connects, with its server's saved login, to the share of each
// path in paths that is on a network share, for one restore, undelete, roll
// back or folder listing, and returns the function that lets them go again.
// A share whose server has no saved login is left to the account the program
// runs as, as for a backup (from the web page no such path gets this far:
// checkWebPath refuses it). A login that fails ends the operation with the
// reason; the shares already held are let go.
func (a *App) holdShares(paths ...string) (release func(), err error) {
	return a.holdSharesCtx(context.Background(), paths...)
}

// holdSharesCtx is holdShares that stops waiting for a server when ctx ends
// (Stop on the run's card): the connection still being made is let go when
// it is done.
func (a *App) holdSharesCtx(ctx context.Context, paths ...string) (release func(), err error) {
	if !useShareLogins || a.config == nil {
		return func() {}, nil
	}
	var held []string
	release = func() {
		for _, root := range held {
			releaseShare(root)
		}
		held = nil
	}
	seen := map[string]bool{}
	for _, p := range paths {
		server, root, ok := splitShare(p)
		if !ok || seen[strings.ToLower(root)] {
			continue
		}
		seen[strings.ToLower(root)] = true
		login := a.savedShareLogin(server)
		if login == nil {
			continue
		}
		if err := acquireShare(ctx, root, login, false); err != nil {
			release()
			return func() {}, fmt.Errorf("cannot connect to %s as %s: %w", root, login.Username, err)
		}
		held = append(held, root)
	}
	return release, nil
}

// restoreTargets are the folders an in-place restore writes to, from the
// snapshot's metadata (RestoreOptions.TargetRoot): each is checked once for
// who, and a share among them is held for the restore with its saved login.
type restoreTargets struct {
	mu       sync.Mutex
	roots    []string
	releases []func()
}

func (t *restoreTargets) add(a *App, who actor, ctx context.Context, root string) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.roots {
		if strings.EqualFold(r, root) {
			return nil
		}
	}
	if err := who.mayWrite(root); err != nil {
		return fmt.Errorf("in-place restore not possible from the web page: the snapshot's original folder %w", err)
	}
	release, err := a.holdSharesCtx(ctx, root)
	if err != nil {
		return err
	}
	t.roots = append(t.roots, root)
	t.releases = append(t.releases, release)
	return nil
}

func (t *restoreTargets) release() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range t.releases {
		r()
	}
	t.releases = nil
}

// ioError is shareIOError for the target on a share that err is about: the
// one its text names, or the only one on a share. With several and none
// named, err is left as it is rather than put on the wrong share.
func (t *restoreTargets) ioError(err error) error {
	if err == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	text := strings.ToLower(err.Error())
	var shares []string
	for _, r := range t.roots {
		if _, root, ok := splitShare(r); ok {
			if textNamesPath(text, strings.ToLower(r)) || textNamesPath(text, strings.ToLower(root)) {
				return shareIOError(r, err)
			}
			shares = append(shares, r)
		}
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		if _, _, ok := splitShare(pe.Path); !ok {
			return err // about a folder on this computer
		}
	}
	if len(shares) == 1 {
		return shareIOError(shares[0], err)
	}
	return err
}

// textNamesPath reports whether text names path p itself or a path below
// it: p followed by the end, a separator, or what ends a path in a message
// (a quote, ':', ',', ';', ')' or a space). \\srv\share is not named by an
// error about \\srv\share2.
func textNamesPath(text, p string) bool {
	p = strings.TrimRight(p, `\/`)
	if p == "" {
		return false
	}
	for from := 0; ; {
		i := strings.Index(text[from:], p)
		if i < 0 {
			return false
		}
		end := from + i + len(p)
		if end == len(text) || strings.ContainsRune(`\/"':,;) `+"\t\r\n", rune(text[end])) {
			return true
		}
		from += i + 1
	}
}

// shareIOError is err with the reason in words (shareIOReason) when path is
// on a network share and err is one of the usual failures there, so a share
// that is full or drops in the middle of a restore ends it with a plain
// reason; anything else is err itself.
func shareIOError(path string, err error) error {
	if err == nil {
		return nil
	}
	_, root, ok := splitShare(path)
	if !ok {
		return err
	}
	reason, ok := shareIOReason(err)
	if !ok || strings.Contains(err.Error(), reason) {
		return err
	}
	return fmt.Errorf("%s (%s): %w", reason, root, err)
}

// shareOf is the share root of path and the user name of its server's saved
// login, for the access log ("" when path is not on a share).
func (a *App) shareOf(path string) (root, username string) {
	server, root, ok := splitShare(path)
	if !ok {
		return "", ""
	}
	if l := a.savedShareLogin(server); l != nil {
		return root, l.Username
	}
	return root, ""
}

// shareFailure is why the saved login for path's share failed to connect,
// or nil.
func shareFailure(failed map[string]error, path string) error {
	if _, root, ok := splitShare(path); ok {
		return failed[strings.ToLower(root)]
	}
	return nil
}

// acquireShare connects to root with login, or counts one more user of the
// connection already made (exact: only if it was made with the same login).
// Only those waiting for root wait while a server is slow; when ctx ends the
// wait stops with ctx's error, and the connection, once made, is let go.
func acquireShare(ctx context.Context, root string, login *ShareLogin, exact bool) error {
	key := strings.ToLower(root)
	server, _, _ := splitShare(root)
	for {
		shareUseMu.Lock()
		c := shareConns[key]
		if dropping := shareDropping[strings.ToLower(server)]; c == nil && dropping != nil {
			// The server's connections are being dropped: a new one waits.
			shareUseMu.Unlock()
			select {
			case <-dropping:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if c != nil && c.closing != nil {
			closing := c.closing
			shareUseMu.Unlock()
			select {
			case <-closing:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if c == nil {
			c = &shareConn{users: 1, as: *login, ready: make(chan struct{})}
			shareConns[key] = c
			shareUseMu.Unlock()
			go connectShareConn(key, root, c)
		} else {
			if exact && (c.as.Username != login.Username || c.as.Password != login.Password) {
				shareUseMu.Unlock()
				return fmt.Errorf("a backup or restore is using %s with the saved login; try the new one when it has finished", root)
			}
			c.users++
			shareUseMu.Unlock()
		}
		select {
		case <-c.ready:
			if c.err != nil {
				return c.err
			}
			return nil
		case <-ctx.Done():
			go func() {
				<-c.ready
				if c.err == nil {
					releaseShare(root)
				}
			}()
			return ctx.Err()
		}
	}
}

// connectShareConn makes the connection c stands for, outside shareUseMu.
// If this session is connected to the server under another user name,
// those connections are dropped and it tries again, but only when no share
// of that server is in use here (the server's IPC$ of a share listing
// included): otherwise that is the reason it fails.
//
// While the server's connections are dropped and this one is made again, the
// server is marked (shareDropping): a share of it that is not connected yet
// waits for that in acquireShare, so the drop cannot cut off a connection
// made meanwhile.
func connectShareConn(key, root string, c *shareConn) {
	err := shareConnect(root, c.as.Username, c.as.Password)
	if err != nil && shareConflict(err) {
		if server, _, ok := splitShare(root); ok {
			skey := strings.ToLower(server)
			shareUseMu.Lock()
			inUse := serverInUseLocked(server, key) || shareDropping[skey] != nil
			var done chan struct{}
			if !inUse {
				done = make(chan struct{})
				shareDropping[skey] = done
			}
			shareUseMu.Unlock()
			if inUse {
				err = fmt.Errorf("another share of \\\\%s is in use under another user name; Windows takes one user name per server: %w", server, err)
			} else {
				shareDropServer(root)
				err = shareConnect(root, c.as.Username, c.as.Password)
				shareUseMu.Lock()
				delete(shareDropping, skey)
				close(done)
				shareUseMu.Unlock()
			}
		}
	}
	shareUseMu.Lock()
	c.err = err
	if err != nil && shareConns[key] == c {
		delete(shareConns, key)
	}
	close(c.ready)
	shareUseMu.Unlock()
}

// serverInUseLocked reports whether a share of server other than the one
// keyed skip is connected or being connected here. Caller holds shareUseMu.
func serverInUseLocked(server, skip string) bool {
	prefix := `\\` + strings.ToLower(server) + `\`
	for k, c := range shareConns {
		if k != skip && strings.HasPrefix(k, prefix) && c.closing == nil {
			return true
		}
	}
	return false
}

// releaseShare counts one user less of root's connection, and lets it go,
// outside shareUseMu, when it was the last.
func releaseShare(root string) {
	key := strings.ToLower(root)
	shareUseMu.Lock()
	c := shareConns[key]
	if c == nil || c.closing != nil || c.users == 0 {
		shareUseMu.Unlock()
		return
	}
	c.users--
	if c.users > 0 {
		shareUseMu.Unlock()
		return
	}
	c.closing = make(chan struct{})
	shareUseMu.Unlock()
	shareDisconnect(root)
	shareUseMu.Lock()
	if shareConns[key] == c {
		delete(shareConns, key)
	}
	close(c.closing)
	shareUseMu.Unlock()
}

// tryShareLogin connects to the share of path with login, checks the folder
// opens and lists, and lets the share go again. While a run holds the share,
// its connection is used, which is only a test of login if it is the same
// login: Windows takes one user name per server at a time, so another one
// cannot be tried until the run has finished.
func tryShareLogin(login *ShareLogin, path string) error {
	_, root, ok := splitShare(path)
	if !ok {
		return fmt.Errorf("%s is not on a network share", path)
	}
	if !useShareLogins {
		return shareOpenable(path)
	}
	if err := acquireShare(context.Background(), root, login, true); err != nil {
		return err
	}
	defer releaseShare(root)
	return shareOpenable(path)
}
