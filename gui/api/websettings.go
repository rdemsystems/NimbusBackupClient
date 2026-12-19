package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WebSettings is the background service's web interface (gui/webui), kept
// in the service's config.json as "webui". Every way of turning it
// on changes this one setting: the text window, salvanza-cli webui, the
// Windows installer, the app's service settings, and for a container the
// environment (SALVANZA_WEBUI and the others, which override it).
//
// The web page itself can never change it.
type WebSettings struct {
	Enabled bool `json:"enabled"`
	// Port is the HTTPS port; 0 means DefaultWebPort.
	Port int `json:"port,omitempty"`
	// Network: listen on every address, for other computers. Without it the
	// page is served on 127.0.0.1 only.
	Network bool `json:"network,omitempty"`
	// CertFile and KeyFile: the administrator's own certificate and key
	// (PEM). Without them the service makes a self-signed one.
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
	// Auth is how people sign in: "" or "system" (the computer's
	// administrators), "password" (the web password, for containers), or
	// "directory" (accounts of an LDAP or Active Directory directory,
	// checked by the service itself: Directory).
	Auth string `json:"auth,omitempty"`
	// AdminGroups are more groups whose members are administrators here
	// (system sign-in), such as "domain admins": names as the system shows
	// them, with or without the domain.
	AdminGroups []string `json:"admin_groups,omitempty"`
	// SudoAdmins (Linux, system sign-in): also let in the accounts sudo
	// allows to run every command.
	SudoAdmins bool `json:"sudo_admins,omitempty"`
	// Directory is the directory of the "directory" sign-in.
	Directory *WebDirectory `json:"directory,omitempty"`
	// ExtraHosts are more host names browsers may use to reach the page, such
	// as a reverse proxy's name or a DNS alias. The computer's own names and
	// addresses need not be listed; a name not known is refused (DNS
	// rebinding).
	ExtraHosts []string `json:"extra_hosts,omitempty"`
	// Allow is who may reach it when Network is on (WebAllow); without it
	// only this computer.
	Allow WebAllow `json:"allow,omitzero"`
	// Deny are addresses and ranges (CIDR) that may never reach it, whatever
	// Allow says, this computer's own included (the deny list wins).
	Deny []string `json:"deny,omitempty"`
	// NeverBlock are addresses and ranges never blocked automatically after
	// repeated incorrect passwords, such as a trusted reverse proxy's (this
	// computer's own never are). Their pauses still apply.
	NeverBlock []string `json:"never_block,omitempty"`
	// BlockMinutes is how long an address is blocked automatically after
	// repeated incorrect passwords; 0 is the default (twice pam_faillock's
	// unlock_time where it is in the sign-in's rules, else
	// DefaultBlockMinutes).
	BlockMinutes int `json:"block_minutes,omitempty"`
	// PasswordHash is the web password's Argon2id hash. Never sent out:
	// PasswordSet says whether there is one.
	PasswordHash string `json:"password_hash,omitempty"`
	PasswordSet  bool   `json:"password_set,omitempty"`
}

// DefaultWebPort is the web interface's port unless another is chosen.
const DefaultWebPort = 18766

// Web sign-in modes.
const (
	WebAuthSystem    = "system"
	WebAuthPassword  = "password"
	WebAuthDirectory = "directory"
)

// WebDirectory is the directory of the "directory" sign-in: the service
// binds to it as the account over TLS (LDAPS, or StartTLS on ldap://; never
// plain text), then checks that the account is in AdminGroup.
type WebDirectory struct {
	// URLs: ldaps://dc1.corp.example, ldap://ldap.corp.example (StartTLS),
	// tried in turn.
	URLs []string `json:"urls,omitempty"`
	// CAFile: PEM certificate authorities for the servers' certificates;
	// empty for the system's.
	CAFile string `json:"ca_file,omitempty"`
	// User: the name to bind as, {user} standing for the account name:
	// "{user}@corp.example" (Active Directory) or
	// "uid={user},ou=people,dc=corp,dc=example". Empty: search with BindDN.
	User string `json:"user,omitempty"`
	// Base: where accounts and groups are searched.
	Base string `json:"base,omitempty"`
	// BindDN and BindPasswordFile: a service account to search with.
	BindDN           string `json:"bind_dn,omitempty"`
	BindPasswordFile string `json:"bind_password_file,omitempty"`
	// AdminGroup: the group (its name or DN) whose members may sign in.
	AdminGroup string `json:"admin_group,omitempty"`
}

// Validate checks a directory setting's form (that the servers answer is
// seen when the web interface starts).
func (d *WebDirectory) Validate() error {
	if d == nil {
		return nil
	}
	for _, u := range d.URLs {
		if !strings.HasPrefix(strings.ToLower(u), "ldaps://") && !strings.HasPrefix(strings.ToLower(u), "ldap://") {
			return fmt.Errorf("web interface: directory server %q is not an ldaps:// or ldap:// address", u)
		}
	}
	if d.User != "" && !strings.Contains(d.User, "{user}") {
		return errors.New("web interface: the directory bind name form must hold {user}")
	}
	for _, s := range []string{d.CAFile, d.User, d.Base, d.BindDN, d.BindPasswordFile, d.AdminGroup} {
		if strings.ContainsAny(s, "\x00\r\n") {
			return errors.New("web interface: a directory setting holds a line break or NUL")
		}
	}
	return nil
}

// Ready says what a "directory" sign-in still lacks ("" when complete).
func (d *WebDirectory) Ready() string {
	switch {
	case d == nil || len(d.URLs) == 0:
		return "no directory server is set (salvanza-cli webui directory -url, or SALVANZA_WEBUI_LDAP_URL)"
	case d.Base == "":
		return "no base DN is set (-base, or SALVANZA_WEBUI_LDAP_BASE)"
	case d.AdminGroup == "":
		return "no administrators' group is set (-group, or SALVANZA_WEBUI_LDAP_ADMIN_GROUP)"
	case d.User == "" && d.BindDN == "":
		return "no bind name form (-user) or service account (-bind-dn) is set"
	case d.BindDN != "" && d.BindPasswordFile == "":
		return "the service account has no password file (-bind-password-file)"
	}
	return ""
}

// PortOrDefault is the port to listen on.
func (w WebSettings) PortOrDefault() int {
	if w.Port == 0 {
		return DefaultWebPort
	}
	return w.Port
}

// AuthMode is the sign-in mode, "system" when not set.
func (w WebSettings) AuthMode() string {
	if w.Auth == "" {
		return WebAuthSystem
	}
	return w.Auth
}

// Validate checks the settings a caller may change.
func (w WebSettings) Validate() error {
	if w.Port < 0 || w.Port > 65535 {
		return fmt.Errorf("web interface: port %d is not a port number", w.Port)
	}
	if w.Auth != "" && w.Auth != WebAuthSystem && w.Auth != WebAuthPassword && w.Auth != WebAuthDirectory {
		return fmt.Errorf("web interface: sign-in %q is not known (system, password or directory)", w.Auth)
	}
	if err := validAdminGroups(w.AdminGroups); err != nil {
		return err
	}
	if err := w.Directory.Validate(); err != nil {
		return err
	}
	if (w.CertFile == "") != (w.KeyFile == "") {
		return errors.New("web interface: give both the certificate and the key file, or neither")
	}
	if len(w.ExtraHosts) > MaxExtraHosts {
		return fmt.Errorf("web interface: at most %d other host names", MaxExtraHosts)
	}
	for _, h := range w.ExtraHosts {
		if !validHostName(h) {
			return fmt.Errorf("web interface: %q is not a host name (letters, digits, dots and hyphens)", h)
		}
	}
	if w.BlockMinutes < 0 || w.BlockMinutes > MaxBlockMinutes {
		return fmt.Errorf("web interface: the blocked address time is from 1 to %d minutes, or 0 for the default", MaxBlockMinutes)
	}
	for _, l := range []struct {
		name string
		list []string
	}{{"deny list", w.Deny}, {"never block list", w.NeverBlock}} {
		if len(l.list) > MaxAllowEntries {
			return fmt.Errorf("web interface: at most %d addresses or ranges on the %s", MaxAllowEntries, l.name)
		}
		for _, e := range l.list {
			if _, err := ParseAllowEntry(e); err != nil {
				return fmt.Errorf("web interface: %s: %w", l.name, err)
			}
		}
	}
	return w.Allow.Validate()
}

// DefaultBlockMinutes is how long an address is blocked automatically when
// no time is set and pam_faillock is not in the sign-in's rules.
const DefaultBlockMinutes = 20

// MaxBlockMinutes is the longest blocked address time that can be set (a
// week).
const MaxBlockMinutes = 7 * 24 * 60

// NormalAddrList is a deny or never block list with each entry in the form
// it is kept (CIDR, a single address without /32 or /128), without
// repeats. Entries that cannot be read are kept as they are, for Validate
// to name.
func NormalAddrList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range in {
		s := strings.TrimSpace(e)
		if p, err := ParseAllowEntry(s); err == nil {
			s = AllowEntryString(p)
		}
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// AddrMatcher checks an address against a deny or never block list.
type AddrMatcher []netip.Prefix

// NewAddrMatcher reads a list (entries that cannot be read are left out:
// the list was checked when it was saved).
func NewAddrMatcher(list []string) AddrMatcher {
	var m AddrMatcher
	for _, e := range list {
		if p, err := ParseAllowEntry(e); err == nil {
			m = append(m, p)
		}
	}
	return m
}

// Contains reports whether ip is on the list.
func (m AddrMatcher) Contains(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	for _, p := range m {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// MaxExtraHosts is how many other host names WebSettings may list.
const MaxExtraHosts = 16

// MaxAdminGroups is how many extra administrator groups WebSettings may
// list.
const MaxAdminGroups = 32

// validAdminGroups checks the extra administrator groups: names of at most
// 256 characters without control characters, commas, semicolons or colons.
func validAdminGroups(groups []string) error {
	if len(groups) > MaxAdminGroups {
		return fmt.Errorf("web interface: at most %d administrator groups", MaxAdminGroups)
	}
	for _, g := range groups {
		if strings.TrimSpace(g) == "" || len(g) > 256 || strings.ContainsAny(g, ",;:") {
			return fmt.Errorf("web interface: %q is not a group name", g)
		}
		// DOMAIN\group or group@domain: both parts given, one domain only.
		if i := strings.IndexAny(g, `\@`); i >= 0 {
			name, domain := g[i+1:], g[:i]
			if g[i] == '@' {
				name, domain = g[:i], g[i+1:]
			}
			if strings.TrimSpace(name) == "" || strings.TrimSpace(domain) == "" || strings.ContainsAny(g[i+1:], `\@`) {
				return fmt.Errorf("web interface: %q is not a group name (DOMAIN\\group or group@domain)", g)
			}
		}
		for _, r := range g {
			if r < 0x20 || r == 0x7f {
				return fmt.Errorf("web interface: %q is not a group name", g)
			}
		}
	}
	return nil
}

// ParseGroupList splits a list of group names given as one string: commas,
// semicolons or line breaks between them (a name may hold spaces, as
// "domain admins" does), without repeats (case ignored).
func ParseGroupList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		f = strings.TrimSpace(f)
		if f != "" && !seen[strings.ToLower(f)] {
			seen[strings.ToLower(f)] = true
			out = append(out, f)
		}
	}
	return out
}

// validHostName accepts a DNS name: labels of letters, digits and hyphens,
// joined by dots, at most 253 characters. No wildcards, ports or addresses
// (addresses are served anyway).
func validHostName(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(h, "."), ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// ParseHostList splits a list of host names given as one string (commas or
// spaces between them), lower case, without repeats.
func ParseHostList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		f = strings.ToLower(strings.TrimSpace(f))
		if f != "" && !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// Public is a copy without the password hash, for answers.
func (w WebSettings) Public() WebSettings {
	w.PasswordSet = w.PasswordHash != ""
	w.PasswordHash = ""
	return w
}

// WebStatus is the answer of GetWebInterface and SetWebInterface: the stored
// setting, what the service uses after the environment's overrides, and
// whether the web interface runs.
type WebStatus struct {
	Stored    WebSettings `json:"stored"`
	Effective WebSettings `json:"effective"`
	// EnvOverrides names the environment variables that override the stored
	// setting (a container's).
	EnvOverrides []string `json:"env_overrides,omitempty"`
	Running      bool     `json:"running"`
	// URL is where a browser on this computer reaches it.
	URL string `json:"url,omitempty"`
	// Fingerprint is the SHA-256 fingerprint of the certificate in use.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Error is why it does not run although it is on.
	Error string `json:"error,omitempty"`
	// SignInNote: why the computer's accounts cannot sign in here (macOS),
	// when that is so.
	SignInNote string `json:"sign_in_note,omitempty"`
	// Allow is who may reach it (Effective.Allow with this computer's
	// cards), as it is shown.
	Allow AllowView `json:"allow"`
	// NATWarning: in a container, many different browsers all seem to come
	// from the container network's gateway, which hides their addresses.
	NATWarning string `json:"nat_warning,omitempty"`
	// ContainerNote: in an application container on the network, that
	// loopback and the container network's gateway count only when listed
	// (ContainerAllowNote).
	ContainerNote string `json:"container_note,omitempty"`
	// Firewall: on Windows, with the web interface on the network, whether
	// the service's inbound rule in Windows Firewall is there.
	Firewall *WebFirewall `json:"firewall,omitempty"`
	// Blocks are the addresses blocked now after repeated incorrect
	// passwords (UnblockWebAddress lifts one).
	Blocks []WebBlock `json:"blocks,omitempty"`
	// BlockMinutes is how long a new block lasts now (Effective.BlockMinutes,
	// or the default it stands for).
	BlockMinutes int `json:"block_minutes,omitempty"`
	// Faillock: pam_faillock is in the rules of the computer's own sign-in
	// (Linux), with its settings.
	Faillock *WebFaillock `json:"faillock,omitempty"`
}

// WebBlock is one address blocked after repeated incorrect passwords: an
// IPv4 address, or an IPv6 address's /64.
type WebBlock struct {
	Addr   string    `json:"addr"`
	Since  time.Time `json:"since"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
}

// WebFaillock is pam_faillock as the web sign-in finds it: Deny incorrect
// passwords within FailIntervalSeconds lock an account for UnlockSeconds
// (0: until an administrator unlocks it).
type WebFaillock struct {
	Deny                int  `json:"deny"`
	FailIntervalSeconds int  `json:"fail_interval_seconds"`
	UnlockSeconds       int  `json:"unlock_seconds"`
	EvenDenyRoot        bool `json:"even_deny_root,omitempty"`
}

// UnblockWebAddress lifts the automatic block of an address (or range, or
// "all") and answers with the new state.
func (c *Client) UnblockWebAddress(addr string) (*WebStatus, error) {
	var st WebStatus
	if err := c.Call("UnblockWebAddress", &st, addr); err != nil {
		return nil, err
	}
	return &st, nil
}

// WebFirewall is the state of the Windows Firewall rule that lets other
// computers reach the web interface's port (the allow list still decides
// who may).
type WebFirewall struct {
	// Name is the rule's name ("Salvanza web interface").
	Name string `json:"name"`
	// Rule: the rule is there, as the service set it.
	Rule bool `json:"rule"`
	// Note says what the rule does, or why there is none.
	Note string `json:"note,omitempty"`
	// Warning: something still keeps other computers out (the rule could
	// not be made, a group policy ignores local rules, all incoming
	// connections are blocked on the active network).
	Warning string `json:"warning,omitempty"`
}

// AllowPreview is the answer of PreviewWebAllow: a changed allow list as it
// would be shown, and the warnings for what it widens.
type AllowPreview struct {
	Allow    WebAllow  `json:"allow"`
	View     AllowView `json:"view"`
	Warnings []string  `json:"warnings,omitempty"`
}

// PreviewWebAllow asks the service how a changed allow list would be shown
// and what it widens.
func (c *Client) PreviewWebAllow(a WebAllow) (*AllowPreview, error) {
	var p AllowPreview
	if err := c.Call("PreviewWebAllow", &p, a); err != nil {
		return nil, err
	}
	return &p, nil
}

// webSettingsKey is the setting's name in config.json.
const webSettingsKey = "webui"

// ReadWebSettingsFile reads the web interface setting from the config.json
// at path (all off when the file or the setting is missing).
func ReadWebSettingsFile(path string) (WebSettings, error) {
	var w WebSettings
	doc, err := readConfigDoc(path)
	if err != nil || doc == nil {
		return w, err
	}
	if raw, ok := doc[webSettingsKey]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &w); err != nil {
			return w, fmt.Errorf("%s: %s: %w", path, webSettingsKey, err)
		}
	}
	return w, nil
}

// EditWebSettingsFile changes the web interface setting in the config.json
// at path while the service is stopped (a running service is told through
// its API instead, as it would write its own copy back). Every other setting
// is kept exactly as it is; the file is replaced in one step and stays
// readable only to its owner.
func EditWebSettingsFile(path string, change func(*WebSettings) error) error {
	doc, err := readConfigDoc(path)
	if err != nil {
		return err
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	var w WebSettings
	if raw, ok := doc[webSettingsKey]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &w); err != nil {
			return fmt.Errorf("%s: %s: %w", path, webSettingsKey, err)
		}
	}
	if err := change(&w); err != nil {
		return err
	}
	w.PasswordSet = false
	if err := w.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(w)
	if err != nil {
		return err
	}
	doc[webSettingsKey] = raw
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return replaceFile(path, out)
}

func readConfigDoc(path string) (map[string]json.RawMessage, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- the service's own config.json
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	return doc, nil
}

func replaceFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	// CreateTemp makes the file readable and writable by its owner only.
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// GetWebInterface asks the service for its web interface setting and state.
func (c *Client) GetWebInterface() (*WebStatus, error) {
	var st WebStatus
	if err := c.Call("GetWebInterface", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SetWebInterface changes the service's web interface setting (not the web
// password: SetWebPassword). The service starts, stops or restarts it at
// once and answers with the new state.
func (c *Client) SetWebInterface(w WebSettings) (*WebStatus, error) {
	w.PasswordHash, w.PasswordSet = "", false
	var st WebStatus
	if err := c.Call("SetWebInterface", &st, w); err != nil {
		return nil, err
	}
	return &st, nil
}

// SetWebPassword sets the web password ("" removes it); the service keeps
// only its hash.
func (c *Client) SetWebPassword(password string) error {
	return c.Call("SetWebPassword", nil, password)
}
