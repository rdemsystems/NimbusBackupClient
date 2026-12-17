//go:build linux

package webui

// SystemAuth signs in administrators of this computer: on Linux root, or a
// member of sudo, wheel or admin, checked against /etc/shadow.
func SystemAuth() Authenticator { return SystemUnixAccounts() }
