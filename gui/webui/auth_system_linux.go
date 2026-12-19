//go:build linux

package webui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// SystemAuth signs in administrators of this computer: on Linux the
// account is checked by PAM through the helper program beside the service
// (salvanza-auth-helper), with the account files as the fallback (PAMAuth).
// Administrators are root, the members of sudo, wheel or admin, and those
// opts.Policy adds, with their groups looked up through the system, so
// directory groups count.
func SystemAuth(opts SystemOptions) Authenticator {
	shadow := SystemUnixAccounts()
	shadow.Policy, shadow.SudoList = opts.Policy, SudoList
	return &PAMAuth{
		Shadow:  shadow,
		Policy:  opts.Policy,
		Helper:  helperPath(),
		Service: pamService,
		Run: func(path string, req authproto.Request) (authproto.Response, error) {
			return RunAuthHelper(path, req, vetHelper)
		},
		Groups: func(account string) (string, uint32, []string, []uint32, error) {
			return LookupGroups(RunCommand, account)
		},
		SudoList: SudoList,
		ResolveGroup: func(name string) (uint32, bool) {
			return ResolveGroupGID(RunCommand, name)
		},
		Domains: winbindDomains.get,
		Debug:   opts.Debug,
	}
}

// winbindDomains are the domains winbind knows, read again in the
// background every 10 minutes.
var winbindDomains = &domainCache{read: func(ctx context.Context) map[string]string { return WinbindDomains(domainsRun(ctx)) }}

// SystemSignInNote is "": the computer's accounts can sign in here.
func SystemSignInNote() string { return "" }

// HelperName is the PAM helper's file name, beside the service program.
const HelperName = "salvanza-auth-helper"

func helperPath() string {
	exe, err := os.Executable()
	if err != nil {
		return filepath.Join("/usr/libexec/salvanza", HelperName)
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Join(filepath.Dir(exe), HelperName)
}

// pamService is "salvanza" when its PAM file is there (the package's, or
// one the administrator made), "" when not.
func pamService() string {
	for _, dir := range []string{"/etc/pam.d", "/usr/lib/pam.d", "/usr/etc/pam.d"} {
		if fi, err := os.Stat(filepath.Join(dir, "salvanza")); err == nil && fi.Mode().IsRegular() {
			return "salvanza"
		}
	}
	return ""
}

// vetHelper runs the helper only when it is a regular file owned by root
// and nobody else may change it or replace it (its folder too): the service
// runs it as root and hands it passwords.
func vetHelper(path string) error {
	if err := rootOnly(path, true); err != nil {
		return err
	}
	return rootOnly(filepath.Dir(path), false)
}

func rootOnly(path string, file bool) error {
	fi, err := os.Stat(path) // #nosec G703 -- the helper's path beside the service's own program or in /usr/libexec, not user input; only its owner and mode are read
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("cannot read its owner")
	}
	if file && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a program file", path)
	}
	if st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s must be owned by root and writable only by root", path)
	}
	return nil
}
