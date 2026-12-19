//go:build !linux && !windows && !(darwin && cgo)

package webui

import "runtime"

// SystemAuth where the computer's accounts cannot be checked by this build:
// macOS without cgo (its accounts are checked through PAM, which needs cgo:
// auth_system_darwin.go), and the BSDs and Solaris. No weaker way is tried
// instead (the command line tools that check a password, such as dscl
// -authonly, take it as an argument, which every user's ps shows), so
// signing in with the computer's accounts is refused with this note. The
// web password is no way out: it is only for containers, so outside one
// nobody can sign in here.
func SystemAuth(SystemOptions) Authenticator { return unavailableAuth{} }

var systemSignInNote = func() string {
	if runtime.GOOS == "darwin" {
		return "nobody can sign in: this build of the service cannot check the Mac's accounts (it was built without cgo, which the Mac's PAM needs), and the web password is only for containers. Install the service from the release archive for macOS"
	}
	return "nobody can sign in: the service cannot check this system's accounts yet, and the web password is only for containers. Use the app or salvanza-cli on this computer, or run the service in a container"
}()

// SystemSignInNote says why the computer's accounts cannot sign in here.
func SystemSignInNote() string { return systemSignInNote }

type unavailableAuth struct{}

func (unavailableAuth) Mode() string { return "system" }

func (unavailableAuth) Check(string, string) (string, error) {
	return "", &UnavailableError{Reason: systemSignInNote}
}
