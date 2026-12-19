//go:build darwin && cgo

package webui

// SystemAuth on macOS: the Mac's own accounts, checked by PAM (OpenPAM with
// pam_opendirectory, as the system's own password dialogs are), then the
// admin group through the membership API, which also sees nested and
// directory groups. The password reaches PAM in memory only (its AUTHTOK
// item, and the conversation when a stack asks), never on a command line,
// and this side's copies are wiped after. Only
// the service build for macOS made with cgo has this (the release archive,
// built on a Mac); a build without cgo refuses with auth_system_other.go's
// message rather than check any other way.

/*
#cgo LDFLAGS: -lpam
#define __STDC_WANT_LIB_EXT1__ 1
#include <security/pam_appl.h>
#include <membership.h>
#include <pwd.h>
#include <grp.h>
#include <stdlib.h>
#include <string.h>

#ifndef PAM_MAX_NUM_MSG
#define PAM_MAX_NUM_MSG 32
#endif

static void salvanza_wipe(char *p) {
	if (p != NULL) {
		size_t n = strlen(p);
		memset_s(p, n, 0, n);
	}
}

// salvanza_conv answers PAM's password prompt with the password (appdata).
// Any other question (a one time code, a new password) fails the
// conversation: only a password is checked here.
static int salvanza_conv(int n, const struct pam_message **msg, struct pam_response **resp, void *data) {
	if (n <= 0 || n > PAM_MAX_NUM_MSG || data == NULL) {
		return PAM_CONV_ERR;
	}
	struct pam_response *r = calloc((size_t)n, sizeof(struct pam_response));
	if (r == NULL) {
		return PAM_BUF_ERR;
	}
	int answered = 0;
	for (int i = 0; i < n; i++) {
		switch (msg[i]->msg_style) {
		case PAM_PROMPT_ECHO_OFF:
			if (answered) {
				goto fail;
			}
			r[i].resp = strdup((const char *)data);
			if (r[i].resp == NULL) {
				goto fail;
			}
			answered = 1;
			break;
		case PAM_ERROR_MSG:
		case PAM_TEXT_INFO:
			break;
		default:
			goto fail;
		}
	}
	*resp = r;
	return PAM_SUCCESS;
fail:
	for (int i = 0; i < n; i++) {
		if (r[i].resp != NULL) {
			salvanza_wipe(r[i].resp);
			free(r[i].resp);
		}
	}
	free(r);
	return PAM_CONV_ERR;
}

// salvanza_pam_check authenticates user with password pw on service, then
// asks the account facility (expired, disabled). step says how far it got:
// 0 pam_start, 1 authenticate, 2 account. canon gets the account's own short
// name.
static int salvanza_pam_check(const char *service, const char *user, const char *pw, const char *rhost, const char *tty, int *step, char *canon, size_t canon_len) {
	struct pam_conv conv = { salvanza_conv, (void *)pw };
	pam_handle_t *h = NULL;
	*step = 0;
	canon[0] = 0;
	int rc = pam_start(service, user, &conv, &h);
	if (rc != PAM_SUCCESS) {
		return rc;
	}
	// Where the sign-in comes from, for the stack's rules and the log.
	if (rhost != NULL && rhost[0] != 0) {
		rc = pam_set_item(h, PAM_RHOST, rhost);
		if (rc == PAM_SUCCESS) {
			rc = pam_set_item(h, PAM_TTY, tty);
		}
		if (rc != PAM_SUCCESS) {
			pam_end(h, rc);
			return rc;
		}
	}
	*step = 1;
	// The Mac's stacks (authorization, checkpw) run pam_opendirectory with
	// use_first_pass: it asks nobody and takes the password already given,
	// as the system's own dialogs hand it over. A stack that asks gets it
	// from the conversation instead.
	rc = pam_set_item(h, PAM_AUTHTOK, pw);
	if (rc != PAM_SUCCESS) {
		pam_end(h, rc);
		return rc;
	}
	rc = pam_authenticate(h, PAM_SILENT | PAM_DISALLOW_NULL_AUTHTOK);
	if (rc == PAM_SUCCESS) {
		*step = 2;
		rc = pam_acct_mgmt(h, PAM_SILENT | PAM_DISALLOW_NULL_AUTHTOK);
	}
	if (rc == PAM_SUCCESS) {
		const void *item = NULL;
		const char *name = user;
		if (pam_get_item(h, PAM_USER, &item) == PAM_SUCCESS && item != NULL) {
			name = (const char *)item;
		}
		struct passwd *pw_ent = getpwnam(name);
		if (pw_ent != NULL && pw_ent->pw_name != NULL) {
			name = pw_ent->pw_name;
		}
		strlcpy(canon, name, canon_len);
	}
	pam_end(h, rc);
	return rc;
}

// salvanza_is_member: 1 a member of group (directly, nested or through the
// directory), 0 not, -1 not known.
static int salvanza_is_member(const char *user, const char *group) {
	uuid_t u, g;
	int is = 0;
	struct passwd *pw_ent = getpwnam(user);
	struct group *gr_ent;
	if (pw_ent == NULL) {
		return -1;
	}
	uid_t uid = pw_ent->pw_uid;
	gr_ent = getgrnam(group);
	if (gr_ent == NULL) {
		return -1;
	}
	gid_t gid = gr_ent->gr_gid;
	if (mbr_uid_to_uuid(uid, u) != 0 || mbr_gid_to_uuid(gid, g) != 0) {
		return -1;
	}
	if (mbr_check_membership(u, g, &is) != 0) {
		return -1;
	}
	return is ? 1 : 0;
}

static const char *salvanza_pam_strerror(int rc) {
	return pam_strerror(NULL, rc);
}
*/
import "C"

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// SystemAuth checks the Mac's own accounts (PAM), and lets in the members
// of admin and of the groups opts.Policy adds (as the Mac names them, such
// as "PBSTEST\Domain Admins" on a Mac bound to Active Directory).
func SystemAuth(opts SystemOptions) Authenticator { return macAuth{policy: opts.Policy} }

// SystemSignInNote: nothing to say, the Mac's accounts can sign in.
func SystemSignInNote() string { return "" }

type macAuth struct{ policy AdminPolicy }

func (macAuth) Mode() string { return "system" }

// pamMu: one check at a time (the server allows 2 at once; OpenPAM modules
// are not all safe to run side by side, nor are getpwnam and getgrnam).
var pamMu sync.Mutex

// macRefusalFloor: a refusal takes at least this long, so the time it takes
// tells nothing. Without it a right password of an account that is not an
// administrator comes back in a few milliseconds, while opendirectory holds
// a wrong one for about 2 seconds (tried on macOS 15): the floor is above
// that.
const macRefusalFloor = 3 * time.Second

// pamServiceName is the PAM service checked: /etc/pam.d/salvanza when the
// administrator made one (their own rules), otherwise "authorization", the
// service of the system's own password dialogs (pam_opendirectory for both
// the password and the account).
func pamServiceName() string {
	if fi, err := os.Stat("/etc/pam.d/salvanza"); err == nil && fi.Mode().IsRegular() {
		return "salvanza"
	}
	return "authorization"
}

func (m macAuth) Check(account, password string) (string, error) {
	return m.CheckFrom(account, password, "")
}

// CheckFrom is Check for a sign-in from ip, which PAM is told (PAM_RHOST).
func (m macAuth) CheckFrom(account, password, ip string) (string, error) {
	start := time.Now()
	name, err := macCheck(account, password, ip, m.policy)
	if err != nil {
		if d := macRefusalFloor - time.Since(start); d > 0 {
			time.Sleep(d)
		}
	}
	return name, err
}

func macCheck(account, password, ip string, policy AdminPolicy) (string, error) {
	account = strings.TrimSpace(account)
	if !validMacAccount(account) {
		return "", refuse(ErrBadPassword, "account name not valid")
	}
	if password == "" || strings.ContainsRune(password, 0) {
		return "", refuse(ErrBadPassword, "empty password or one with a NUL")
	}
	service := C.CString(pamServiceName())
	defer C.free(unsafe.Pointer(service))
	user := C.CString(account)
	defer C.free(unsafe.Pointer(user))
	pw := C.CString(password)
	defer func() {
		C.salvanza_wipe(pw)
		C.free(unsafe.Pointer(pw))
	}()
	if strings.ContainsRune(ip, 0) {
		ip = ""
	}
	rhost := C.CString(ip)
	defer C.free(unsafe.Pointer(rhost))
	tty := C.CString(authproto.TTY)
	defer C.free(unsafe.Pointer(tty))
	var canon [256]C.char
	var step C.int
	pamMu.Lock()
	defer pamMu.Unlock() // getpwnam and getgrnam share static storage too
	rc := C.salvanza_pam_check(service, user, pw, rhost, tty, &step, &canon[0], C.size_t(len(canon)))
	if rc != C.PAM_SUCCESS {
		what := C.GoString(C.salvanza_pam_strerror(rc))
		switch {
		case step == 0:
			return "", &UnavailableError{Reason: "PAM cannot be started here: " + what}
		case rc == C.PAM_CONV_ERR:
			return "", refuse(ErrBadPassword, "PAM asked for more than a password (a second factor or a new password): "+what)
		case step == 2:
			return "", refuse(ErrBadPassword, "password accepted, account refused by PAM: "+what)
		default:
			return "", refuse(ErrBadPassword, fmt.Sprintf("refused by PAM: %s", what))
		}
	}
	name := C.GoString(&canon[0])
	if name == "" {
		name = account
	}
	cname := C.CString(name)
	defer C.free(unsafe.Pointer(cname))
	admin := macMember(cname, "admin")
	if admin == 1 {
		return name, nil
	}
	qualified := false
	for _, g := range policy.Groups {
		if _, d := splitGroupName(g); d != "" {
			qualified = true
		}
	}
	if qualified {
		policy.Domains = macDomains.get()
	}
	for _, g := range policy.Groups {
		// As given; a name with a domain also in the domain's other form
		// when the Mac's own binding names both (the DNS name and the short
		// name of the Active Directory node, "PBSTEST\Domain Admins").
		// Never by the bare name when a domain was given, and never a short
		// name guessed from the DNS name: either could be another domain's
		// group of the same name.
		cands := []string{g}
		if forms := policy.QualifiedForms(g); len(forms) > 0 {
			cands = forms
		}
		for _, cand := range cands {
			if cand != "" && macMember(cname, cand) == 1 {
				return name, nil
			}
		}
	}
	if admin == 0 {
		return "", ErrNotAdmin
	}
	return "", refuse(ErrBadPassword, "password accepted, admin group membership not known")
}

// macMember is salvanza_is_member for the group named group.
func macMember(user *C.char, group string) C.int {
	cgroup := C.CString(group)
	defer C.free(unsafe.Pointer(cgroup))
	return C.salvanza_is_member(user, cgroup)
}

// validMacAccount: a name PAM is given at all: printable, no path or
// separator characters, at most 255 bytes. One backslash is allowed between
// a domain and a name (PBSTEST\alice), the form a Mac bound to Active
// Directory knows.
func validMacAccount(s string) bool {
	if s == "" || len(s) > 255 {
		return false
	}
	if domain, name, ok := strings.Cut(s, `\`); ok {
		if domain == "" || name == "" || strings.Contains(name, `\`) {
			return false
		}
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == ':' || r == '/' {
			return false
		}
	}
	return true
}
