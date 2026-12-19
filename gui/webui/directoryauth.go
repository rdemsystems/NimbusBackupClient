package webui

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
)

// DirectoryConfig is the directory sign-in (DirectoryAuth): Active
// Directory or another LDAP directory, always over TLS (LDAPS, or StartTLS
// on ldap://, never plain text).
type DirectoryConfig struct {
	// URLs are the directory's servers, tried in turn:
	// ldaps://dc1.corp.example or ldap://ldap.corp.example (StartTLS).
	URLs []string
	// CAFile is a PEM file of the certificate authorities the servers'
	// certificates are checked against; empty for the system's.
	CAFile string
	// UserTemplate is the name to bind as, with {user} for the account
	// name: "{user}@corp.example" (Active Directory, the UPN) or
	// "uid={user},ou=people,dc=corp,dc=example" (a DN). Empty: the account
	// is searched for with BindDN.
	UserTemplate string
	// BaseDN is where accounts and groups are searched.
	BaseDN string
	// BindDN and BindPassword are a service account that may search, for
	// a directory without a template.
	BindDN, BindPassword string
	// AdminGroup is the group whose members are administrators here: its
	// name (cn) or its DN. Nested groups count on Active Directory.
	AdminGroup string
	// Timeout is how long one server may take (10 s when 0).
	Timeout time.Duration
}

// dirConn is the part of an LDAP connection used (an *ldap.Conn).
type dirConn interface {
	Bind(username, password string) error
	Search(req *ldap.SearchRequest) (*ldap.SearchResult, error)
	WhoAmI(controls []ldap.Control) (*ldap.WhoAmIResult, error)
	Close() error
}

// DirectoryAuth checks a sign-in against a directory: a simple bind as the
// account over TLS, then membership of the administrators' group.
type DirectoryAuth struct {
	cfg  DirectoryConfig
	tls  *tls.Config
	dial func(u string) (dirConn, error)
}

// NewDirectoryAuth checks cfg and reads its certificate authorities.
func NewDirectoryAuth(cfg DirectoryConfig) (*DirectoryAuth, error) {
	if len(cfg.URLs) == 0 {
		return nil, errors.New("directory sign-in: no server is set (an ldaps:// or ldap:// address)")
	}
	for _, u := range cfg.URLs {
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "ldaps" && pu.Scheme != "ldap") || pu.Hostname() == "" {
			return nil, fmt.Errorf("directory sign-in: %q is not an ldaps:// or ldap:// address", u)
		}
	}
	if strings.TrimSpace(cfg.BaseDN) == "" {
		return nil, errors.New("directory sign-in: no base DN is set (where accounts and groups are searched)")
	}
	if strings.TrimSpace(cfg.AdminGroup) == "" {
		return nil, errors.New("directory sign-in: no administrators' group is set")
	}
	if cfg.UserTemplate == "" && cfg.BindDN == "" {
		return nil, errors.New("directory sign-in: set the bind name form ({user}@corp.example or a DN with {user}), or a service account to search with")
	}
	if cfg.UserTemplate != "" && !strings.Contains(cfg.UserTemplate, "{user}") {
		return nil, errors.New("directory sign-in: the bind name form must hold {user}")
	}
	if cfg.BindDN != "" && cfg.BindPassword == "" {
		return nil, errors.New("directory sign-in: the service account has no password (its password file)")
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 10 * time.Second
	}
	tc := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CAFile != "" {
		data, err := os.ReadFile(cfg.CAFile) // #nosec G304 -- a file the administrator named
		if err != nil {
			return nil, fmt.Errorf("directory sign-in: the certificate authority file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(data) {
			return nil, fmt.Errorf("directory sign-in: %s holds no certificate this service can use%s", cfg.CAFile, pemProblem(data))
		}
		tc.RootCAs = pool
	}
	if cfg.UserTemplate != "" && upnTemplate(cfg.UserTemplate) {
		if _, dom := accountNames(cfg.UserTemplate); dom == "" || strings.Contains(dom, "{user}") {
			return nil, errors.New("directory sign-in: the bind name form must end in the domain, as {user}@corp.example")
		}
	}
	d := &DirectoryAuth{cfg: cfg, tls: tc}
	d.dial = d.dialTLS
	return d, nil
}

// pemProblem says why the first certificate of a PEM file cannot be used,
// such as the negative serial number of Samba's temporary certificate.
func pemProblem(data []byte) string {
	block, _ := pem.Decode(data)
	if block == nil {
		return " (no PEM block)"
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		if strings.Contains(err.Error(), "negative serial") {
			return ": " + err.Error() + " (Samba's temporary certificate has one: give the directory a proper certificate, or set GODEBUG=x509negativeserial=1 in the service's environment)"
		}
		return ": " + err.Error()
	}
	return ""
}

// Mode is "directory" (the sign-in page asks for an account and password,
// as for "system").
func (d *DirectoryAuth) Mode() string { return "directory" }

// dialTLS connects to one server over TLS: LDAPS, or StartTLS on ldap://.
// A server that will not start TLS is not used.
func (d *DirectoryAuth) dialTLS(u string) (dirConn, error) {
	pu, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	tc := d.tls.Clone()
	tc.ServerName = pu.Hostname()
	dialer := &net.Dialer{Timeout: d.cfg.Timeout}
	var c *ldap.Conn
	switch pu.Scheme {
	case "ldaps":
		c, err = ldap.DialURL(u, ldap.DialWithTLSConfig(tc), ldap.DialWithDialer(dialer))
		if err != nil {
			return nil, err
		}
	case "ldap":
		c, err = ldap.DialURL(u, ldap.DialWithDialer(dialer))
		if err != nil {
			return nil, err
		}
		// The time limit covers StartTLS too: a server that accepts the
		// connection and then says nothing must not hold the check.
		c.SetTimeout(d.cfg.Timeout)
		if err := c.StartTLS(tc); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("StartTLS refused or failed (plain text is never used): %w", err)
		}
	default:
		return nil, fmt.Errorf("%s: not ldaps:// or ldap://", u)
	}
	c.SetTimeout(d.cfg.Timeout)
	return c, nil
}

func (d *DirectoryAuth) connect() (dirConn, error) {
	var errs []string
	for _, u := range d.cfg.URLs {
		c, err := d.dial(u)
		if err == nil {
			return c, nil
		}
		errs = append(errs, u+": "+err.Error())
	}
	return nil, &UnavailableError{Reason: "The directory cannot be reached, so the sign-in cannot be checked now.", Detail: "no server answered over TLS: " + strings.Join(errs, "; ")}
}

// accountNames reads a typed account: alice, alice@corp.example or
// CORP\alice, as its own name and the domain typed ("" for none).
func accountNames(account string) (short, domain string) {
	if i := strings.LastIndexByte(account, '\\'); i >= 0 {
		return account[i+1:], account[:i]
	}
	if i := strings.LastIndexByte(account, '@'); i >= 0 {
		return account[:i], account[i+1:]
	}
	return account, ""
}

// upnTemplate: the template names a UPN (user@domain), not a DN.
func upnTemplate(t string) bool { return strings.Contains(t, "@") && !strings.Contains(t, "=") }

var userAttrs = []string{"sAMAccountName", "uid", "userPrincipalName"}

// Check binds as the account with its password, then checks that it is in
// the administrators' group. It returns the account's own name in the
// directory (sAMAccountName, else uid).
func (d *DirectoryAuth) Check(account, password string) (string, error) {
	account = strings.TrimSpace(account)
	if !validPAMName(account) {
		return "", refuse(ErrBadPassword, "account name not valid")
	}
	// An empty password would be an unauthenticated bind, which succeeds.
	if password == "" || strings.ContainsRune(password, 0) {
		return "", refuse(ErrBadPassword, "empty password or one with a NUL")
	}
	short, domain := accountNames(account)
	if short == "" {
		return "", refuse(ErrBadPassword, "account name not valid")
	}
	upnForm := upnTemplate(d.cfg.UserTemplate)
	// shortDomain is a NetBIOS domain typed (CORP\alice): the directory
	// must confirm it after the bind (who am I), as it cannot be told from
	// the DNS name.
	shortDomain := ""
	if upnForm && domain != "" {
		// Only this directory's own domain: alice@other.example would bind
		// as another domain's account.
		_, tdom := accountNames(d.cfg.UserTemplate)
		switch {
		case !strings.Contains(domain, "."):
			shortDomain = domain
		case !sameDomain(domain, tdom, nil):
			return "", refuse(ErrBadPassword, "the account's domain "+domain+" is not this directory's ("+tdom+")")
		}
	}
	c, err := d.connect()
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	var entry *ldap.Entry
	bindName := ""
	switch {
	case d.cfg.UserTemplate == "":
		if err := c.Bind(d.cfg.BindDN, d.cfg.BindPassword); err != nil {
			return "", &UnavailableError{Reason: "The directory refused the service's own account, so the sign-in cannot be checked now.", Detail: d.cfg.BindDN + ": " + err.Error()}
		}
		upnTerm := ""
		if strings.Contains(account, "@") {
			upnTerm = "(userPrincipalName=" + ldap.EscapeFilter(account) + ")"
		}
		filter := fmt.Sprintf("(&(|(objectClass=person)(objectClass=posixAccount))(|(sAMAccountName=%s)(uid=%s)%s))",
			ldap.EscapeFilter(short), ldap.EscapeFilter(short), upnTerm)
		e, err := d.one(c, d.cfg.BaseDN, ldap.ScopeWholeSubtree, filter)
		if err != nil {
			return "", refuse(ErrBadPassword, "account not found in the directory: "+err.Error())
		}
		// The bind below is to this entry's own DN, so the entry is the
		// account whose password is checked.
		entry, bindName = e, e.DN
	case upnForm:
		bindName = strings.ReplaceAll(d.cfg.UserTemplate, "{user}", short)
	default:
		bindName = strings.ReplaceAll(d.cfg.UserTemplate, "{user}", ldap.EscapeDN(short))
	}
	if err := c.Bind(bindName, password); err != nil {
		return "", refuse(ErrBadPassword, directoryBindDetail(err))
	}
	switch {
	case entry != nil:
		if err := c.Bind(d.cfg.BindDN, d.cfg.BindPassword); err != nil {
			// Back to the service account to read the group.
			return "", refuse(ErrBadPassword, "password accepted, but the service account cannot bind again: "+err.Error())
		}
	case !upnForm:
		e, err := d.one(c, bindName, ldap.ScopeBaseObject, "(objectClass=*)")
		if err != nil {
			return "", refuse(ErrBadPassword, "password accepted, but the account's entry cannot be read: "+err.Error())
		}
		entry = e
	default:
		e, err := d.boundEntry(c, bindName, short, shortDomain)
		if err != nil {
			return "", refuse(ErrBadPassword, "password accepted, but "+err.Error())
		}
		entry = e
	}
	// The account's own name in the directory, never the name typed: a
	// memberUid test with the typed name could match another account. An
	// entry with neither attribute is refused: the session would be held by
	// a name the password check again (and the group tests) could not find.
	name := firstNonEmpty(entry.GetAttributeValue("sAMAccountName"), entry.GetAttributeValue("uid"))
	if name == "" {
		return "", refuse(ErrBadPassword, "password accepted, but the directory entry "+entry.DN+" has neither sAMAccountName nor uid, so the account cannot be named")
	}
	admin, err := d.isAdmin(c, entry.DN, name)
	if err != nil {
		return "", refuse(ErrBadPassword, "password accepted, "+errAdminUnknown.Error()+": "+err.Error())
	}
	if !admin {
		return "", ErrNotAdmin
	}
	return name, nil
}

// boundEntry finds the entry of the account bound as the UPN upn, and makes
// sure it is that account: the server's own answer to "who am I" (RFC 4532)
// when it gives one, else the entry holding that UPN, else (an account with
// no UPN set binds by sAMAccountName@its DNS domain) the account named short
// in that domain. shortDomain, a NetBIOS domain typed (CORP\alice), must be
// the domain the server names in its answer (u:CORP\alice) or, when it
// names none, the NetBIOS name of the directory's own domain.
func (d *DirectoryAuth) boundEntry(c dirConn, upn, short, shortDomain string) (*ldap.Entry, error) {
	who := ""
	if res, err := c.WhoAmI(nil); err == nil && res != nil {
		who = res.AuthzID
	}
	if shortDomain != "" {
		u, ok := strings.CutPrefix(who, "u:")
		_, whoDomain := accountNames(u)
		switch {
		case ok && strings.Contains(u, `\`):
			if !strings.EqualFold(whoDomain, shortDomain) {
				return nil, fmt.Errorf("the domain typed (%s) is not the one the directory names for this account (%q)", shortDomain, who)
			}
		default:
			// No DOMAIN\name answer (Samba gives an empty one): the
			// domain's own short name from its partition record.
			_, tdom := accountNames(upn)
			nb, err := d.netbiosName(c, tdom)
			if err != nil {
				return nil, fmt.Errorf("the domain typed (%s) cannot be confirmed: %v", shortDomain, err)
			}
			if !strings.EqualFold(nb, shortDomain) {
				return nil, fmt.Errorf("the domain typed (%s) is not this directory's (%s)", shortDomain, nb)
			}
		}
	}
	if dn, ok := strings.CutPrefix(who, "dn:"); ok && dn != "" {
		e, err := d.one(c, dn, ldap.ScopeBaseObject, "(objectClass=*)")
		if err != nil {
			return nil, fmt.Errorf("the account's entry cannot be read: %v", err)
		}
		return e, nil
	}
	whoName := ""
	if u, ok := strings.CutPrefix(who, "u:"); ok {
		whoName, _ = accountNames(u)
	}
	e, err := d.one(c, d.cfg.BaseDN, ldap.ScopeWholeSubtree,
		fmt.Sprintf("(&(objectClass=person)(userPrincipalName=%s))", ldap.EscapeFilter(upn)))
	if err != nil {
		_, tdom := accountNames(upn)
		e, err = d.one(c, d.cfg.BaseDN, ldap.ScopeWholeSubtree,
			fmt.Sprintf("(&(objectClass=person)(sAMAccountName=%s))", ldap.EscapeFilter(short)))
		if err != nil {
			return nil, fmt.Errorf("the account's entry is not under %s: %v", d.cfg.BaseDN, err)
		}
		if !strings.EqualFold(dnDomain(e.DN), tdom) {
			return nil, fmt.Errorf("the entry found (%s) is not in the domain %s", e.DN, tdom)
		}
	}
	if whoName != "" && !strings.EqualFold(whoName, e.GetAttributeValue("sAMAccountName")) {
		return nil, fmt.Errorf("the entry found (%s) is not the account the directory signed in (%s)", e.DN, who)
	}
	return e, nil
}

// netbiosName is the short (NetBIOS) name Active Directory gives the
// domain dnsDomain: the nETBIOSName of its crossRef under CN=Partitions in
// the configuration partition the root DSE names.
func (d *DirectoryAuth) netbiosName(c dirConn, dnsDomain string) (string, error) {
	limit := int(d.cfg.Timeout / time.Second)
	root, err := c.Search(ldap.NewSearchRequest("", ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, limit, false,
		"(objectClass=*)", []string{"configurationNamingContext"}, nil))
	if err != nil {
		return "", fmt.Errorf("the root DSE: %v", err)
	}
	conf := ""
	if len(root.Entries) == 1 {
		conf = root.Entries[0].GetAttributeValue("configurationNamingContext")
	}
	if conf == "" {
		return "", errors.New("the directory names no configuration partition")
	}
	res, err := c.Search(ldap.NewSearchRequest("CN=Partitions,"+conf, ldap.ScopeSingleLevel, ldap.NeverDerefAliases, 2, limit, false,
		fmt.Sprintf("(&(objectClass=crossRef)(dnsRoot=%s)(nETBIOSName=*))", ldap.EscapeFilter(dnsDomain)), []string{"nETBIOSName"}, nil))
	if err != nil {
		return "", fmt.Errorf("the domain's partition record: %v", err)
	}
	if len(res.Entries) != 1 {
		return "", fmt.Errorf("%d partition records name %s", len(res.Entries), dnsDomain)
	}
	nb := res.Entries[0].GetAttributeValue("nETBIOSName")
	if nb == "" {
		return "", errors.New("the domain's partition record has no NetBIOS name")
	}
	return nb, nil
}

// dnDomain is the DNS domain of a DN's DC parts: corp.example for
// CN=alice,CN=Users,DC=corp,DC=example.
func dnDomain(dn string) string {
	p, err := ldap.ParseDN(dn)
	if err != nil {
		return ""
	}
	var labels []string
	for _, rdn := range p.RDNs {
		for _, a := range rdn.Attributes {
			if strings.EqualFold(a.Type, "dc") {
				labels = append(labels, a.Value)
			}
		}
	}
	return strings.Join(labels, ".")
}

// one finds exactly one entry.
func (d *DirectoryAuth) one(c dirConn, base string, scope int, filter string) (*ldap.Entry, error) {
	res, err := c.Search(ldap.NewSearchRequest(base, scope, ldap.NeverDerefAliases, 2, int(d.cfg.Timeout/time.Second), false,
		filter, userAttrs, nil))
	if err != nil {
		return nil, err
	}
	switch len(res.Entries) {
	case 0:
		return nil, errors.New("no entry")
	case 1:
		return res.Entries[0], nil
	}
	return nil, errors.New("more than one entry matches")
}

// groupDN is the administrators' group's DN: as set, or found by its cn.
func (d *DirectoryAuth) groupDN(c dirConn) (string, error) {
	g := strings.TrimSpace(d.cfg.AdminGroup)
	if strings.Contains(g, "=") {
		return g, nil
	}
	filter := fmt.Sprintf("(&(|(objectClass=group)(objectClass=groupOfNames)(objectClass=groupOfUniqueNames)(objectClass=posixGroup))(cn=%s))", ldap.EscapeFilter(g))
	res, err := c.Search(ldap.NewSearchRequest(d.cfg.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2,
		int(d.cfg.Timeout/time.Second), false, filter, []string{"cn"}, nil))
	if err != nil {
		return "", fmt.Errorf("the group %q cannot be searched: %v", g, err)
	}
	switch len(res.Entries) {
	case 0:
		return "", fmt.Errorf("the group %q is not in the directory under %s", g, d.cfg.BaseDN)
	case 1:
		return res.Entries[0].DN, nil
	}
	return "", fmt.Errorf("more than one group is named %q: give its DN", g)
}

// isAdmin: the account is in the administrators' group. Active Directory
// answers for nested groups too (LDAP_MATCHING_RULE_IN_CHAIN); other
// directories by the group's member, uniqueMember or memberUid.
func (d *DirectoryAuth) isAdmin(c dirConn, userDN, name string) (bool, error) {
	gdn, err := d.groupDN(c)
	if err != nil {
		return false, err
	}
	limit := int(d.cfg.Timeout / time.Second)
	chain := fmt.Sprintf("(memberOf:1.2.840.113556.1.4.1941:=%s)", ldap.EscapeFilter(gdn))
	if res, err := c.Search(ldap.NewSearchRequest(userDN, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, limit, false,
		chain, []string{"1.1"}, nil)); err == nil && len(res.Entries) > 0 {
		return true, nil
	}
	direct := fmt.Sprintf("(|(member=%s)(uniqueMember=%s))", ldap.EscapeFilter(userDN), ldap.EscapeFilter(userDN))
	if name != "" {
		direct = fmt.Sprintf("(|(member=%s)(uniqueMember=%s)(memberUid=%s))", ldap.EscapeFilter(userDN), ldap.EscapeFilter(userDN), ldap.EscapeFilter(name))
	}
	res, err := c.Search(ldap.NewSearchRequest(gdn, ldap.ScopeBaseObject, ldap.NeverDerefAliases, 1, limit, false,
		direct, []string{"1.1"}, nil))
	if err != nil {
		return false, fmt.Errorf("the group cannot be read: %v", err)
	}
	return len(res.Entries) > 0, nil
}

// adDataCodes are Active Directory's reasons for a refused bind (the
// "data" field of its message).
var adDataCodes = map[string]string{
	"525": "account not known",
	"52e": "incorrect account name or password",
	"530": "sign-in not permitted at this time (logon hours)",
	"531": "sign-in not permitted from this computer",
	"532": "the password has expired: change it first",
	"533": "the account is disabled",
	"701": "the account has expired",
	"773": "the password must be changed first",
	"775": "the account is locked out",
}

// directoryBindDetail is the access log's reason for a refused bind.
func directoryBindDetail(err error) string {
	var le *ldap.Error
	if errors.As(err, &le) {
		msg := ""
		if le.Err != nil {
			msg = le.Err.Error()
		}
		if le.ResultCode == ldap.LDAPResultInvalidCredentials {
			low := strings.ToLower(msg)
			if i := strings.Index(low, "data "); i >= 0 {
				code := strings.TrimSpace(low[i+5:])
				if j := strings.IndexAny(code, ", "); j >= 0 {
					code = code[:j]
				}
				if why, ok := adDataCodes[code]; ok {
					return "refused by the directory: " + why
				}
			}
			return "incorrect account name or password (the directory refused the bind)"
		}
		return fmt.Sprintf("refused by the directory (LDAP result %d): %s", le.ResultCode, msg)
	}
	return "refused by the directory: " + err.Error()
}
