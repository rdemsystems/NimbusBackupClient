//go:build !linux && !windows

package webui

// SystemAuth on macOS (and other systems) cannot check an account's password
// safely without cgo: the service is built without it, and the command line
// tools that can check one (dscl -authonly) take the password as an argument,
// where every user's ps shows it. Sign-in with the computer's accounts is
// off there; the web password (SALVANZA_WEB_AUTH=password) works instead.
func SystemAuth() Authenticator { return unavailableAuth{} }

type unavailableAuth struct{}

func (unavailableAuth) Mode() string { return "system" }

func (unavailableAuth) Check(string, string) (string, error) {
	return "", &UnavailableError{Reason: "signing in with this computer's accounts is not available on this system yet: set a web password instead (SALVANZA_WEB_AUTH=password, or Web interface in the text window)"}
}
