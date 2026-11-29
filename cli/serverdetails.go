package main

// The server details file: what the restore and backup wizards of the
// recovery ISO ask for (the server, user name, datastore, the server's
// certificate fingerprint and, when the person chooses, the password), kept
// on a USB stick so the next run need not ask again.
//
//   salvanza-cli server-details save -file F
//   salvanza-cli server-details load -file F
//   salvanza-cli server-details info -file F
//   salvanza-cli server-details fingerprint -baseurl URL
//
// The values go in and out through the environment and standard output,
// never as arguments, which ps shows to everyone on the computer:
//
//   SALVANZA_SERVER_URL, SALVANZA_SERVER_USER, SALVANZA_SERVER_DATASTORE,
//   SALVANZA_SERVER_FINGERPRINT, SALVANZA_SERVER_PASSWORD (optional),
//   SALVANZA_FILE_PASSWORD (optional: protects the whole file).
//
// A protected file holds the details encrypted with AES-256-GCM under a key
// made from the file password with scrypt; nothing in it can be read, or
// changed unnoticed, without that password. An unprotected file is plain
// JSON. load prints one "name<TAB>value" line for each value it has.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"pbscommon"

	"golang.org/x/crypto/scrypt"
)

const (
	detailsFormat  = "salvanza-server-details"
	detailsVersion = 1
	// scrypt's cost: 32 MiB and well under a second on an old PC, and the
	// same N, r and p that Proxmox's own key files use.
	detailsScryptN = 1 << 15
	detailsScryptR = 8
	detailsScryptP = 1
)

// Exit codes of load (and info), which the wizards tell apart.
const (
	detailsExitError         = 1 // not a server details file, or it cannot be read
	detailsExitNeedsPassword = 2 // protected, and no file password was given
	detailsExitWrongPassword = 3 // the password does not open it, or it was changed
)

// serverDetails are the values a file holds.
type serverDetails struct {
	Server      string `json:"server"`
	Username    string `json:"username"`
	Datastore   string `json:"datastore"` // "store1" or "store1/namespace"
	Fingerprint string `json:"fingerprint,omitempty"`
	Password    string `json:"password,omitempty"`
}

type detailsKDF struct {
	Name string `json:"name"`
	N    int    `json:"n"`
	R    int    `json:"r"`
	P    int    `json:"p"`
	Salt []byte `json:"salt"`
}

// detailsFile is the file as stored: the details themselves when it is not
// protected, else the KDF, nonce and encrypted details.
type detailsFile struct {
	Format    string      `json:"format"`
	Version   int         `json:"version"`
	Protected bool        `json:"protected"`
	KDF       *detailsKDF `json:"kdf,omitempty"`
	Nonce     []byte      `json:"nonce,omitempty"`
	Data      []byte      `json:"data,omitempty"`
	// The details themselves, in a file that is not protected.
	Server      string `json:"server,omitempty"`
	Username    string `json:"username,omitempty"`
	Datastore   string `json:"datastore,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Password    string `json:"password,omitempty"`
}

var errWrongPassword = errors.New("the password does not open this file, or the file was changed")
var errNeedsPassword = errors.New("this file is protected by a password")

// detailsAAD ties the encrypted details to this format and version.
func detailsAAD() []byte { return []byte(fmt.Sprintf("%s v%d", detailsFormat, detailsVersion)) }

func detailsKey(password string, k *detailsKDF) ([]byte, error) {
	return scrypt.Key([]byte(password), k.Salt, k.N, k.R, k.P, 32)
}

// check says what is wrong with d's values, or nil. A tab or a line break in
// a value would break load's output.
func (d *serverDetails) check() error {
	if !strings.HasPrefix(d.Server, "https://") || len(d.Server) <= len("https://") {
		return fmt.Errorf("the server address must start with https://")
	}
	if !strings.Contains(d.Username, "@") {
		return fmt.Errorf("the user name must include its realm after an @")
	}
	if d.Datastore == "" || strings.HasPrefix(d.Datastore, "/") {
		return fmt.Errorf("the datastore is missing")
	}
	for _, v := range []string{d.Server, d.Username, d.Datastore, d.Fingerprint, d.Password} {
		if strings.ContainsAny(v, "\t\r\n") {
			return fmt.Errorf("a value contains a tab or a line break")
		}
	}
	return nil
}

// sealDetails makes the file for d, protected when filePassword is not empty.
func sealDetails(d serverDetails, filePassword string) ([]byte, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	f := detailsFile{Format: detailsFormat, Version: detailsVersion}
	if filePassword == "" {
		f.Server, f.Username, f.Datastore, f.Fingerprint, f.Password = d.Server, d.Username, d.Datastore, d.Fingerprint, d.Password
		return json.MarshalIndent(f, "", "  ")
	}
	k := &detailsKDF{Name: "scrypt", N: detailsScryptN, R: detailsScryptR, P: detailsScryptP, Salt: make([]byte, 16)}
	if _, err := rand.Read(k.Salt); err != nil {
		return nil, err
	}
	key, err := detailsKey(filePassword, k)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	f.Protected, f.KDF = true, k
	f.Nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(f.Nonce); err != nil {
		return nil, err
	}
	f.Data = gcm.Seal(nil, f.Nonce, plain, detailsAAD())
	return json.MarshalIndent(f, "", "  ")
}

// parseDetailsFile reads the outer file without opening it.
func parseDetailsFile(b []byte) (*detailsFile, error) {
	var f detailsFile
	if err := json.Unmarshal(b, &f); err != nil || f.Format != detailsFormat {
		return nil, fmt.Errorf("not a Salvanza server details file")
	}
	if f.Version != detailsVersion {
		return nil, fmt.Errorf("server details file version %d is not known to this version", f.Version)
	}
	return &f, nil
}

// openDetails returns the details in file b, opened with filePassword when
// it is protected.
func openDetails(b []byte, filePassword string) (*serverDetails, error) {
	f, err := parseDetailsFile(b)
	if err != nil {
		return nil, err
	}
	if !f.Protected {
		d := &serverDetails{Server: f.Server, Username: f.Username, Datastore: f.Datastore, Fingerprint: f.Fingerprint, Password: f.Password}
		if err := d.check(); err != nil {
			return nil, fmt.Errorf("the file's server details are not complete: %w", err)
		}
		return d, nil
	}
	if filePassword == "" {
		return nil, errNeedsPassword
	}
	k := f.KDF
	// Limits on what a file may ask for, so a made-up one cannot make the
	// wizard use gigabytes of memory.
	if k == nil || k.Name != "scrypt" || k.N < 2 || k.N > 1<<20 || k.N&(k.N-1) != 0 ||
		k.R < 1 || k.R > 32 || k.P < 1 || k.P > 16 || len(k.Salt) < 8 {
		return nil, fmt.Errorf("the file's protection settings are not valid")
	}
	key, err := detailsKey(filePassword, k)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(f.Nonce) != gcm.NonceSize() {
		return nil, errWrongPassword
	}
	plain, err := gcm.Open(nil, f.Nonce, f.Data, detailsAAD())
	if err != nil {
		return nil, errWrongPassword
	}
	var d serverDetails
	if err := json.Unmarshal(plain, &d); err != nil {
		return nil, errWrongPassword
	}
	return &d, nil
}

// writeDetailsLines prints d for the wizards: one "name<TAB>value" line per
// value that is set.
func writeDetailsLines(w io.Writer, d *serverDetails) {
	for _, kv := range [][2]string{
		{"server", d.Server}, {"username", d.Username}, {"datastore", d.Datastore},
		{"fingerprint", d.Fingerprint}, {"password", d.Password},
	} {
		if kv[1] != "" {
			_, _ = fmt.Fprintf(w, "%s\t%s\n", kv[0], kv[1])
		}
	}
}

// writeFileSafely writes b to path through a file beside it, so a stick
// pulled out half way leaves the old file, not half a new one.
func writeFileSafely(path string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".salvanza-server-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err = tmp.Write(b); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

func serverDetailsMain() {
	os.Exit(runServerDetails(os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

// runServerDetails is the subcommand, with its environment and output
// passed in so the tests can run it.
func runServerDetails(args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	usage := "Usage: salvanza-cli server-details save|load|info -file FILE, or fingerprint -baseurl URL\n" +
		"The values come from and go to SALVANZA_SERVER_URL, _USER, _DATASTORE, _FINGERPRINT, _PASSWORD\n" +
		"and SALVANZA_FILE_PASSWORD in the environment; see the bare-metal recovery manual."
	if len(args) < 1 {
		_, _ = fmt.Fprintln(stderr, usage)
		return detailsExitError
	}
	action := args[0]
	fs := flag.NewFlagSet("server-details "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("file", "", "the server details file")
	baseURL := fs.String("baseurl", "", "with fingerprint: the server's address, https://host:8007")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() > 0 {
		_, _ = fmt.Fprintln(stderr, usage)
		return detailsExitError
	}
	fail := func(code int, err error) int {
		_, _ = fmt.Fprintln(stderr, "server-details:", err)
		return code
	}
	switch action {
	case "fingerprint":
		if *baseURL == "" {
			return fail(detailsExitError, errors.New("-baseurl is missing"))
		}
		fp, err := pbscommon.FetchServerFingerprint(*baseURL)
		if err != nil {
			return fail(detailsExitError, err)
		}
		_, _ = fmt.Fprintln(stdout, fp)
		return 0
	case "save":
		if *file == "" {
			return fail(detailsExitError, errors.New("-file is missing"))
		}
		d := serverDetails{
			Server:      getenv("SALVANZA_SERVER_URL"),
			Username:    getenv("SALVANZA_SERVER_USER"),
			Datastore:   getenv("SALVANZA_SERVER_DATASTORE"),
			Fingerprint: getenv("SALVANZA_SERVER_FINGERPRINT"),
			Password:    getenv("SALVANZA_SERVER_PASSWORD"),
		}
		b, err := sealDetails(d, getenv("SALVANZA_FILE_PASSWORD"))
		if err != nil {
			return fail(detailsExitError, err)
		}
		if err := writeFileSafely(*file, append(b, '\n')); err != nil {
			return fail(detailsExitError, err)
		}
		return 0
	case "info", "load":
		if *file == "" {
			return fail(detailsExitError, errors.New("-file is missing"))
		}
		b, err := os.ReadFile(*file)
		if err != nil {
			return fail(detailsExitError, err)
		}
		if action == "info" {
			f, err := parseDetailsFile(b)
			if err != nil {
				return fail(detailsExitError, err)
			}
			if f.Protected {
				_, _ = fmt.Fprintln(stdout, "protected")
			} else {
				_, _ = fmt.Fprintln(stdout, "plain")
			}
			return 0
		}
		d, err := openDetails(b, getenv("SALVANZA_FILE_PASSWORD"))
		switch {
		case errors.Is(err, errNeedsPassword):
			return fail(detailsExitNeedsPassword, err)
		case errors.Is(err, errWrongPassword):
			return fail(detailsExitWrongPassword, err)
		case err != nil:
			return fail(detailsExitError, err)
		}
		writeDetailsLines(stdout, d)
		return 0
	}
	_, _ = fmt.Fprintln(stderr, usage)
	return detailsExitError
}
