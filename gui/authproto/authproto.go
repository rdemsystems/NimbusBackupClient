// Package authproto is what the background service and its PAM helper
// (gui/authhelper, the salvanza-auth-helper program) say to each other: one
// Request as JSON on the helper's standard input, one Response as JSON on its
// standard output. The helper checks one sign-in and exits.
package authproto

// Request asks the helper to check one sign-in.
type Request struct {
	// Service is the PAM service, the name of the file in /etc/pam.d.
	Service string `json:"service"`
	// User is the account name as it was typed.
	User string `json:"user"`
	// Password is sent as bytes (base64 in JSON), so both sides can wipe
	// their copies.
	Password []byte `json:"password"`
	// RHost is the address the sign-in comes from, set as PAM_RHOST so
	// pam_access's remote rules, pam_faillock and the system's log see it.
	RHost string `json:"rhost,omitempty"`
}

// TTY is the PAM_TTY the helper sets: not a terminal, a name rules can
// match (pam_access's "salvanza-web").
const TTY = "salvanza-web"

// Results of a check.
const (
	// ResultOK: the password is right and the account may sign in now.
	ResultOK = "ok"
	// ResultRefused: PAM refused the sign-in (Step and Code say where).
	ResultRefused = "refused"
	// ResultError: PAM is there but could not check (pam_start failed).
	ResultError = "error"
	// ResultUnavailable: PAM cannot be used here at all (no libpam, no
	// libc to load it with, not run as root): the service checks
	// /etc/shadow instead.
	ResultUnavailable = "unavailable"
)

// Steps of a check, where a refusal happened.
const (
	StepStart        = "start"
	StepAuth         = "authenticate"
	StepAccount      = "account"
	StepConversation = "conversation"
)

// Response is the helper's answer.
type Response struct {
	Result string `json:"result"`
	Step   string `json:"step,omitempty"`
	// Code is the PAM return code, Message its text (pam_strerror).
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// Notes are the messages PAM's modules gave with a refusal ("Your
	// account has been locked"), for the access log.
	Notes []string `json:"notes,omitempty"`
	// User is the account's own name as the system knows it (getpwnam of
	// PAM_USER): alice, alice@corp.example or CORP\alice, as sssd or winbind
	// is set to name it. Empty when the lookup failed.
	User string `json:"user,omitempty"`
	// UserKnown: User, UID and Groups come from the system's account lookup.
	UserKnown bool   `json:"user_known,omitempty"`
	UID       uint32 `json:"uid,omitempty"`
	// Groups are the names of every group of the account (getgrouplist):
	// local, LDAP and Active Directory groups alike, the primary one too.
	Groups []string `json:"groups,omitempty"`
	// GIDs are the numbers of those groups. The computer's own administrator
	// groups (sudo, wheel, admin) are matched by number against /etc/group,
	// so a directory group that happens to have one of those names does not
	// count as one.
	GIDs []uint32 `json:"gids,omitempty"`
	// GroupsError says why the groups could not be listed.
	GroupsError string `json:"groups_error,omitempty"`
}
