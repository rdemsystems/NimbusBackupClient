package main

// The options every command that talks to a Proxmox Backup Server shares
// (restore, list, snapshot, prune, namespace and the others), how a command's
// line is read (options and plain arguments in any order, as the official
// proxmox-backup-client takes them), and the client those options make.

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"clientcommon"
	"pbscommon"
)

// stdout is where a command's own output goes: the real standard output,
// kept before the protocol code's progress lines are sent elsewhere (quiet).
var stdout io.Writer = os.Stdout

// pbsOpts are the connection, key and output options of one command. The
// names are this program's (-baseurl, -authid, -namespace and so on, as for
// backup-folder); the official client's spellings (-repository, -ns,
// -output-format) are taken too.
type pbsOpts struct {
	repository  string
	baseURL     string
	fingerprint string
	authID      string
	secret      string
	username    string
	password    string
	datastore   string
	namespace   string

	keyFile       string
	keyFD         int
	keyPassphrase string
	cryptMode     string
	outputFormat  string
	verbose       bool
	withKey       bool
	withOutput    bool
	nsGiven       bool
	resolvedCrypt *pbscommon.CryptConfig
	cryptResolved bool
	quietDone     bool
}

// register adds the options to fs. withKey adds the encryption key options,
// withOutput -output-format.
func (o *pbsOpts) register(fs *flag.FlagSet, withKey, withOutput bool) {
	o.withKey, o.withOutput = withKey, withOutput
	fs.StringVar(&o.repository, "repository", "", "The server and datastore as the official client writes them, [[auth-id@]host[:port]:]datastore (PBS_REPOSITORY); -baseurl, -datastore and -authid override its parts")
	fs.StringVar(&o.baseURL, "baseurl", "", "Base URL of the server, for example https://192.168.1.10:8007")
	fs.StringVar(&o.fingerprint, "certfingerprint", "", "The server certificate's SHA-256 fingerprint (PBS_FINGERPRINT), for a server without a certificate from a known authority")
	fs.StringVar(&o.fingerprint, "fingerprint", "", "Same as -certfingerprint")
	fs.StringVar(&o.authID, "authid", "", "API token (user@realm!token) or user (user@realm) to log in as (PBS_AUTH_ID)")
	fs.StringVar(&o.secret, "secret", "", "The API token's secret, or the user's password (PBS_PASSWORD); better given through the environment, a file or a file descriptor than on the command line")
	fs.StringVar(&o.username, "pbsusername", "", "PBS user for a password login (with -pbspassword); same as -authid with a user")
	fs.StringVar(&o.password, "pbspassword", "", "Password of -pbsusername (asked for when left out)")
	fs.StringVar(&o.datastore, "datastore", "", "Datastore name (PBS_DATASTORE)")
	fs.Func("namespace", "Namespace, for example dept/team (PBS_NAMESPACE); the root namespace when left out", func(v string) error {
		o.namespace, o.nsGiven = v, true
		return nil
	})
	fs.Func("ns", "Same as -namespace", func(v string) error {
		o.namespace, o.nsGiven = v, true
		return nil
	})
	fs.BoolVar(&o.verbose, "verbose", false, "Show the protocol's progress lines on standard error")
	if withKey {
		fs.StringVar(&o.keyFile, "keyfile", "", "Encryption key file (as proxmox-backup-client key create writes it), for an encrypted snapshot")
		fs.IntVar(&o.keyFD, "keyfd", -1, "Read the encryption key from this open file descriptor instead of a -keyfile")
		fs.StringVar(&o.keyPassphrase, "keyfile-passphrase", "", "Passphrase of a protected key (better PBS_ENCRYPTION_PASSWORD or its _FD, _FILE and _CMD forms; asked for when left out)")
		fs.StringVar(&o.cryptMode, "crypt-mode", "", "encrypt, sign-only or none: none ignores the key; encrypt and sign-only need one (default: encrypt when a key is given)")
	}
	if withOutput {
		fs.StringVar(&o.outputFormat, "output-format", "text", "text, json or json-pretty")
	}
}

// resolve fills what the command line left out from the environment, as the
// official client does, and checks what is needed is there.
func (o *pbsOpts) resolve() error {
	var envURL, envAuth, envSecret, envStore, envFP string
	pbscommon.ApplyPBSEnvVars(&envURL, &envAuth, &envSecret, &envStore, &envFP)
	if o.repository != "" {
		a, h, p, d, err := pbscommon.ParseRepoURL(o.repository)
		if err != nil {
			return err
		}
		envURL, envStore = fmt.Sprintf("https://%s:%s", h, p), d
		// The repository's auth-id defaults to root@pam: only one written
		// in it counts over PBS_AUTH_ID.
		if strings.Contains(o.repository, "@") || envAuth == "" {
			envAuth = a
		}
	}
	if o.baseURL == "" {
		o.baseURL = envURL
	}
	if o.datastore == "" {
		o.datastore = envStore
	}
	if o.authID == "" {
		o.authID = envAuth
	}
	if o.secret == "" {
		o.secret = envSecret
	}
	if o.fingerprint == "" {
		o.fingerprint = envFP
	}
	if !o.nsGiven {
		o.namespace = pbscommon.NamespaceFromEnv()
	}
	o.namespace = strings.Trim(o.namespace, "/")
	if o.username != "" {
		o.authID = o.username
		if o.password != "" {
			o.secret = o.password
		}
	}
	if o.withOutput {
		switch o.outputFormat {
		case "text", "json", "json-pretty":
		default:
			return fmt.Errorf("-output-format is %q: use text, json or json-pretty", o.outputFormat)
		}
	}
	if o.withKey {
		switch o.cryptMode {
		case "", pbscommon.CryptModeNone, pbscommon.CryptModeEncrypt, pbscommon.CryptModeSignOnly:
		default:
			return fmt.Errorf("-crypt-mode is %q: use encrypt, sign-only or none", o.cryptMode)
		}
		if o.keyFile != "" && o.keyFD >= 0 {
			return errors.New("-keyfile and -keyfd both given: use one")
		}
	}
	var missing []string
	if o.baseURL == "" {
		missing = append(missing, "-baseurl (or -repository, PBS_REPOSITORY)")
	}
	if o.datastore == "" {
		missing = append(missing, "-datastore (or -repository, PBS_REPOSITORY)")
	}
	if o.authID == "" {
		missing = append(missing, "-authid (or PBS_AUTH_ID)")
	}
	if len(missing) > 0 {
		return errors.New("Missing options: " + strings.Join(missing, ", "))
	}
	if o.secret == "" {
		if isToken(o.authID) {
			return fmt.Errorf("no secret for the API token %s: give -secret or PBS_PASSWORD", o.authID)
		}
		pw, err := promptSecret(fmt.Sprintf("Password for %s: ", o.authID))
		if err != nil {
			return fmt.Errorf("no password for %s and none could be asked for: %w", o.authID, err)
		}
		o.secret = pw
	}
	return nil
}

func isToken(authID string) bool { return strings.Contains(authID, "!") }

// promptSecret asks on the terminal without echo, the question on standard
// error so standard output stays the command's own.
func promptSecret(label string) (string, error) {
	save := os.Stdout
	os.Stdout = os.Stderr
	defer func() { os.Stdout = save }()
	return clientcommon.PromptPassword(label)
}

// quiet sends what the protocol code prints on standard output (the session
// it opens, chunk counts) to standard error with -verbose, and nowhere
// otherwise, so a command's own output (a listing, JSON, an archive on
// standard output) is all that standard output carries.
func (o *pbsOpts) quiet() {
	if o.quietDone {
		return
	}
	o.quietDone = true
	if o.verbose {
		os.Stdout = os.Stderr
		return
	}
	if devnull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0); err == nil {
		os.Stdout = devnull
	} else {
		os.Stdout = os.Stderr
	}
}

// client makes a client for the REST calls (and, with a snapshot set, a
// reader session). A user (no ! in the auth-id) logs in with its password
// for a ticket; a token sends its secret with every request.
func (o *pbsOpts) client() (*pbscommon.PBSClient, error) {
	o.quiet()
	c := &pbscommon.PBSClient{
		BaseURL:          strings.TrimRight(o.baseURL, "/"),
		CertFingerPrint:  o.fingerprint,
		Datastore:        o.datastore,
		Namespace:        o.namespace,
		Insecure:         o.fingerprint != "",
		CompressionLevel: pbscommon.CompressionFastest,
	}
	if isToken(o.authID) {
		c.AuthID, c.Secret = o.authID, o.secret
		return c, nil
	}
	c.Username, c.Password = o.authID, o.secret
	if err := c.ObtainTicket(); err != nil {
		return nil, err
	}
	return c, nil
}

// readerFor opens a reader session on one snapshot.
func (o *pbsOpts) readerFor(s snapshotRef, crypt *pbscommon.CryptConfig) (*pbscommon.PBSClient, error) {
	c, err := o.client()
	if err != nil {
		return nil, err
	}
	c.Manifest = pbscommon.BackupManifest{BackupType: s.Type, BackupID: s.ID, BackupTime: s.Time.Unix()}
	c.Crypt = crypt
	c.Connect(true, s.Type)
	return c, nil
}

// crypt is the key the options give, nil for none (or -crypt-mode none).
func (o *pbsOpts) crypt() (*pbscommon.CryptConfig, error) {
	if o.cryptResolved {
		return o.resolvedCrypt, nil
	}
	o.cryptResolved = true
	if !o.withKey || o.cryptMode == pbscommon.CryptModeNone {
		return nil, nil
	}
	cfg, source, err := o.keyConfig()
	if err != nil {
		return nil, err
	}
	if cfg == nil {
		if o.cryptMode == pbscommon.CryptModeEncrypt || o.cryptMode == pbscommon.CryptModeSignOnly {
			return nil, fmt.Errorf("-crypt-mode %s needs a key: give -keyfile or -keyfd", o.cryptMode)
		}
		return nil, nil
	}
	pass := o.keyPassphrase
	if pass == "" && cfg.KDF != nil {
		if pass, err = encryptionPassword(source); err != nil {
			return nil, err
		}
	}
	c, err := cfg.CryptConfig([]byte(pass))
	if err != nil {
		return nil, fmt.Errorf("unlocking the key %s: %w", source, err)
	}
	o.resolvedCrypt = c
	return c, nil
}

// keyConfig reads the key from -keyfile or -keyfd; nil when neither is given.
// source names it for messages.
func (o *pbsOpts) keyConfig() (cfg *pbscommon.KeyConfig, source string, err error) {
	switch {
	case o.keyFile != "":
		cfg, err = pbscommon.LoadKeyConfig(o.keyFile)
		return cfg, o.keyFile, err
	case o.keyFD >= 0:
		raw, err := pbscommon.ReadFD(o.keyFD)
		if err != nil {
			return nil, "", fmt.Errorf("reading the key from file descriptor %d: %w", o.keyFD, err)
		}
		cfg, err := pbscommon.ParseKeyConfig(raw)
		return cfg, fmt.Sprintf("file descriptor %d", o.keyFD), err
	}
	return nil, "", nil
}

// encryptionPassword is the passphrase of a protected key: PBS_ENCRYPTION_PASSWORD
// (and its other forms), or asked for on the terminal.
func encryptionPassword(source string) (string, error) {
	if pw, ok, err := pbscommon.EncryptionPassword(); err != nil {
		return "", err
	} else if ok {
		return pw, nil
	}
	pw, err := promptSecret(fmt.Sprintf("Passphrase for the key %s: ", source))
	if err != nil {
		return "", fmt.Errorf("the key %s needs its passphrase (PBS_ENCRYPTION_PASSWORD or -keyfile-passphrase): %w", source, err)
	}
	return pw, nil
}

// parseLine reads a command's line: options and plain arguments in any
// order ("--" ends the options). It returns the plain arguments.
func parseLine(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.Init(fs.Name(), flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, nil
		}
		used := len(args) - len(rest)
		if used > 0 && args[used-1] == "--" {
			return append(pos, rest...), nil
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// cmdSpec describes one command for its help and its line.
type cmdSpec struct {
	name    string // "snapshot list"
	args    string // "<snapshot> <archive-name> <target>"
	summary string
	min     int // plain arguments needed
	max     int // most plain arguments taken (-1: any number)
}

// parse reads the line for spec, prints the help for -help (exit 0) and
// stops on anything wrong (exit 1).
func (spec cmdSpec) parse(fs *flag.FlagSet, args []string) []string {
	pos, err := parseLine(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		spec.usage(os.Stdout, fs)
		os.Exit(0)
	}
	if err == nil && len(pos) < spec.min {
		err = fmt.Errorf("missing arguments: %s", spec.args)
	}
	if err == nil && spec.max >= 0 && len(pos) > spec.max {
		err = fmt.Errorf("too many arguments %q: the command takes %s", pos[spec.max:], orNone(spec.args))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "salvanza-cli %s: %v\nRun salvanza-cli %s -help for the options.\n", spec.name, err, spec.name)
		os.Exit(1)
	}
	return pos
}

func orNone(s string) string {
	if s == "" {
		return "no arguments"
	}
	return s
}

func (spec cmdSpec) usage(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprintf(w, "Usage: salvanza-cli %s [options] %s\n\n%s\n\nOptions:\n", spec.name, spec.args, spec.summary)
	save := fs.Output()
	fs.SetOutput(w)
	fs.PrintDefaults()
	fs.SetOutput(save)
	fmt.Fprint(w, "\nThe server can also come from the PBS_* environment variables, as for proxmox-backup-client.\nThe command line manual is docs/manual/CLI.md in the source.\n")
}

// fail prints a command's error and exits 1.
func fail(name string, err error) {
	fmt.Fprintf(os.Stderr, "salvanza-cli %s: %v\n", name, err)
	os.Exit(1)
}

// snapshotRef is a backup group (Time zero) or a snapshot, written as the
// official client writes them: host/name or host/name/2026-12-05T10:00:00Z.
type snapshotRef struct {
	Type, ID string
	Time     time.Time
}

func (s snapshotRef) isGroup() bool { return s.Time.IsZero() }

func (s snapshotRef) String() string {
	if s.isGroup() {
		return s.Type + "/" + s.ID
	}
	return s.Type + "/" + s.ID + "/" + rfc3339(s.Time)
}

func rfc3339(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

var backupTypes = []string{"host", "vm", "ct"}

// parseSnapshotRef reads a group or a snapshot. needSnapshot refuses a group,
// needGroup a snapshot.
func parseSnapshotRef(s string, needSnapshot, needGroup bool) (snapshotRef, error) {
	parts := strings.Split(strings.Trim(s, "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" {
		return snapshotRef{}, fmt.Errorf("%q is not a backup group (type/id, for example host/web1) or snapshot (host/web1/2026-12-05T10:00:00Z)", s)
	}
	ok := false
	for _, t := range backupTypes {
		ok = ok || parts[0] == t
	}
	if !ok {
		return snapshotRef{}, fmt.Errorf("%q: the backup type is %q; it is host, vm or ct", s, parts[0])
	}
	ref := snapshotRef{Type: parts[0], ID: parts[1]}
	if len(parts) == 3 {
		t, err := parseSnapshotTime(parts[2])
		if err != nil {
			return snapshotRef{}, fmt.Errorf("%q: %v", s, err)
		}
		ref.Time = t
	}
	if needSnapshot && ref.isGroup() {
		return snapshotRef{}, fmt.Errorf("%q is a backup group: give a snapshot, type/id/time (salvanza-cli snapshot list %s lists them)", s, s)
	}
	if needGroup && !ref.isGroup() {
		return snapshotRef{}, fmt.Errorf("%q is a snapshot: give its backup group, type/id", s)
	}
	return ref, nil
}

func parseSnapshotTime(v string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t.UTC(), nil
		}
	}
	if n, err := parseEpoch(v); err == nil {
		return time.Unix(n, 0).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("the time %q is not like 2026-12-05T10:00:00Z", v)
}

func parseEpoch(v string) (int64, error) {
	var n int64
	if v == "" {
		return 0, errors.New("empty")
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int64(c-'0')
	}
	return n, nil
}

// latestSnapshot finds the newest finished snapshot of a group (one with a
// manifest), as the official client does for a group given to restore.
func latestSnapshot(c *pbscommon.PBSClient, g snapshotRef) (snapshotRef, error) {
	list, err := c.ListGroupSnapshots(g.Type, g.ID)
	if err != nil {
		return snapshotRef{}, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].BackupTime > list[j].BackupTime })
	for _, m := range list {
		for _, f := range m.Files {
			if f.Filename == pbscommon.ManifestBlobName {
				return snapshotRef{Type: g.Type, ID: g.ID, Time: time.Unix(m.BackupTime, 0).UTC()}, nil
			}
		}
	}
	if len(list) == 0 {
		return snapshotRef{}, fmt.Errorf("backup group %s does not contain any snapshots", g)
	}
	return snapshotRef{}, fmt.Errorf("backup group %s does not contain any finished snapshots", g)
}
