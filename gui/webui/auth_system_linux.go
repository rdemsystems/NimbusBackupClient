//go:build linux

package webui

// SystemAuth signs in administrators of this computer: on Linux root, or a
// member of sudo, wheel or admin, checked against /etc/shadow.
func SystemAuth() Authenticator { return SystemUnixAccounts() }

// SystemSignInNote is "": the computer's accounts can sign in here.
func SystemSignInNote() string { return "" }
