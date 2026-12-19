package webui

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A known browser is one that has signed in to an account here before. Its
// cookie (knownCookieName: the account's name as typed, in lower case, and
// an expiry, signed with a key the service makes when it starts) lets it
// past that account name's lock on the web (Server.acct; it is still
// warned before the attempt that locks it), so guesses aimed at an account
// from elsewhere cannot keep its own administrator out. It is not a
// sign-in: the password is checked as always, and the pauses per address
// and over every address still apply. A browser knows one account at a time
// (the last it signed in to). The key is kept in the service's settings
// folder (LoadKnownKey), so known browsers stay known across restarts;
// deleting that file and restarting the service forgets every one.
const (
	knownCookieName = "__Host-salvanza_known"
	knownLife       = 30 * 24 * time.Hour
	knownKeySize    = 32
)

var (
	knownKeyMu  sync.Mutex
	knownKeyVal []byte
)

// newKnownKey is a new random key.
func newKnownKey() []byte {
	b := make([]byte, knownKeySize)
	if _, err := rand.Read(b); err != nil {
		panic(err) // crypto/rand does not fail on supported systems
	}
	return b
}

// knownKey is the key known browser cookies are signed with: the one
// LoadKnownKey read or made, else one made now for this run only.
func knownKey() []byte {
	knownKeyMu.Lock()
	defer knownKeyMu.Unlock()
	if knownKeyVal == nil {
		knownKeyVal = newKnownKey()
	}
	return knownKeyVal
}

// LoadKnownKey reads the known browser key from path (readable by the
// service's account only), or makes one and saves it there when the file
// is missing, cannot be read or is not a key. With path "" the key lasts
// for this run only. debug, when set, is told when a new key is made or
// cannot be saved.
func LoadKnownKey(path string, debug func(string)) {
	say := func(s string) {
		if debug != nil {
			debug(s)
		}
	}
	knownKeyMu.Lock()
	defer knownKeyMu.Unlock()
	if path == "" {
		if knownKeyVal == nil {
			knownKeyVal = newKnownKey()
		}
		return
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the service's own settings folder
	if err == nil && len(data) == knownKeySize {
		knownKeyVal = data
		return
	}
	if err == nil {
		say("Web interface: the known browser key file is not a key, so a new one is made and browsers must sign in again to be known")
	} else if !os.IsNotExist(err) {
		say("Web interface: the known browser key cannot be read, so a new one is made and browsers must sign in again to be known: " + err.Error())
	}
	knownKeyVal = newKnownKey()
	if err := writePrivate(path, knownKeyVal); err != nil {
		say("Web interface: the known browser key cannot be saved, so known browsers are forgotten when the service restarts: " + err.Error())
	}
}

// accountName is an account name as the account pause counts it: as typed,
// in lower case.
func accountName(account string) string {
	return strings.ToLower(strings.TrimSpace(account))
}

func knownMAC(name string, exp int64) []byte {
	m := hmac.New(sha256.New, knownKey())
	m.Write([]byte("salvanza known browser\x00" + name + "\x00" + strconv.FormatInt(exp, 10)))
	return m.Sum(nil)
}

// setKnown marks the browser as known for account (after a right password).
func (s *Server) setKnown(w http.ResponseWriter, account string) {
	name := accountName(account)
	exp := s.o.Now().Add(knownLife).Unix()
	enc := base64.RawURLEncoding
	v := enc.EncodeToString([]byte(name)) + "." + strconv.FormatInt(exp, 10) + "." + enc.EncodeToString(knownMAC(name, exp))
	http.SetCookie(w, &http.Cookie{Name: knownCookieName, Value: v, Path: "/", MaxAge: int(knownLife / time.Second),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

// knownBrowser reports whether the request carries a valid known browser
// cookie for account.
// knownCountKey is what a known browser's own count of incorrect passwords
// is kept under (Server.kb): its cookie, which names the account.
func knownCountKey(r *http.Request) string {
	c, err := r.Cookie(knownCookieName)
	if err != nil {
		return ""
	}
	return "known:" + c.Value
}

func (s *Server) knownBrowser(r *http.Request, account string) bool {
	c, err := r.Cookie(knownCookieName)
	if err != nil {
		return false
	}
	parts := strings.Split(c.Value, ".")
	if len(parts) != 3 {
		return false
	}
	enc := base64.RawURLEncoding
	name, err1 := enc.DecodeString(parts[0])
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	mac, err3 := enc.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || string(name) != accountName(account) || s.o.Now().Unix() > exp {
		return false
	}
	return hmac.Equal(mac, knownMAC(string(name), exp))
}
