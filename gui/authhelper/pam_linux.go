//go:build linux && (amd64 || arm64)

package main

// PAM through libpam.so.0 and libc.so.6, loaded at run time with purego. On
// these two processors (both LP64, little endian) the C structures read here
// have the same layout:
//
//	struct pam_message  { int msg_style; const char *msg; }        16 bytes
//	struct pam_response { char *resp; int resp_retcode; }           16 bytes
//	struct pam_conv     { int (*conv)(...); void *appdata_ptr; }    16 bytes
//	struct passwd       { char *pw_name; char *pw_passwd; uid_t pw_uid; gid_t pw_gid; ... }
//	struct group        { char *gr_name; ... }
//
// C memory is only touched through libc's memcpy, so no Go pointer is made
// from a C address.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/salvanza/salvanza_client/gui/authproto"
)

// Linux-PAM's values (security/_pam_types.h).
const (
	pamSuccess             = 0
	pamBufErr              = 5
	pamConvErr             = 19
	pamDisallowNullAuthtok = 0x0001
	pamUserItem            = 2
	pamTTYItem             = 3
	pamRHostItem           = 4
	pamPromptEchoOff       = 1
	pamErrorMsg            = 3
	pamTextInfo            = 4
	pamMaxNumMsg           = 32
)

var (
	cMalloc       func(size uintptr) uintptr
	cCalloc       func(n, size uintptr) uintptr
	cFree         func(p uintptr)
	cStrlen       func(p uintptr) uintptr
	cToC          func(dst uintptr, src *byte, n uintptr) uintptr // memcpy into C memory
	cFromC        func(dst *byte, src uintptr, n uintptr) uintptr // memcpy out of C memory
	cMemset       func(p uintptr, c int32, n uintptr) uintptr
	cGetpwnam     func(name *byte) uintptr
	cGetgrgid     func(gid uint32) uintptr
	cGetgrouplist func(user *byte, group uint32, groups *uint32, ngroups *int32) int32

	pamStart        func(service, user *byte, conv uintptr, pamh *uintptr) int32
	pamAuthenticate func(h uintptr, flags int32) int32
	pamAcctMgmt     func(h uintptr, flags int32) int32
	pamEnd          func(h uintptr, status int32) int32
	pamGetItem      func(h uintptr, item int32, out *uintptr) int32
	pamSetItem      func(h uintptr, item int32, value *byte) int32
	pamStrerror     func(h uintptr, code int32) uintptr
)

var (
	loadOnce sync.Once
	loadErr  error
)

// load opens libc and libpam and binds the functions used. A missing
// library or symbol is an error, never a panic.
func load() error {
	loadOnce.Do(func() {
		libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("libc.so.6 cannot be loaded: %w", err)
			return
		}
		libpam, err := purego.Dlopen("libpam.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			loadErr = fmt.Errorf("libpam.so.0 cannot be loaded (is libpam installed?): %w", err)
			return
		}
		binds := []struct {
			fn   any
			lib  uintptr
			name string
		}{
			{&cMalloc, libc, "malloc"}, {&cCalloc, libc, "calloc"}, {&cFree, libc, "free"},
			{&cStrlen, libc, "strlen"}, {&cToC, libc, "memcpy"}, {&cFromC, libc, "memcpy"},
			{&cMemset, libc, "memset"}, {&cGetpwnam, libc, "getpwnam"}, {&cGetgrgid, libc, "getgrgid"},
			{&cGetgrouplist, libc, "getgrouplist"},
			{&pamStart, libpam, "pam_start"}, {&pamAuthenticate, libpam, "pam_authenticate"},
			{&pamAcctMgmt, libpam, "pam_acct_mgmt"}, {&pamEnd, libpam, "pam_end"},
			{&pamGetItem, libpam, "pam_get_item"}, {&pamSetItem, libpam, "pam_set_item"},
			{&pamStrerror, libpam, "pam_strerror"},
		}
		for _, b := range binds {
			if _, err := purego.Dlsym(b.lib, b.name); err != nil {
				loadErr = fmt.Errorf("%s not found: %w", b.name, err)
				return
			}
			purego.RegisterLibFunc(b.fn, b.lib, b.name)
		}
	})
	return loadErr
}

// conv is the state of the one check this process makes.
var conv struct {
	password []byte
	// answered: the password was given once. A second prompt is not the
	// password (a one time code, a new password) and is refused.
	answered bool
	// more: PAM asked for more than the password.
	more bool
	// notes are the messages PAM's modules showed (such as winbind's "Your
	// account has been locked"), for the access log.
	notes []string
}

// maxNotes and maxNoteLen bound what a module's messages may add.
const (
	maxNotes   = 4
	maxNoteLen = 200
)

func addNote(p uintptr) {
	if p == 0 || len(conv.notes) >= maxNotes {
		return
	}
	s := strings.TrimSpace(strings.ToValidUTF8(goString(p), "?"))
	if len(s) > maxNoteLen {
		s = s[:maxNoteLen]
	}
	if s != "" {
		conv.notes = append(conv.notes, s)
	}
}

// converse is the PAM conversation function: the first prompt with echo
// off gets the password; messages are ignored; anything else (a prompt
// with echo on, a second hidden prompt) fails the conversation.
func converse(n, msgs, resp, _ uintptr) uintptr {
	count := int(int32(uint32(n)))
	if count <= 0 || count > pamMaxNumMsg || msgs == 0 || resp == 0 {
		return pamConvErr
	}
	ptrs := make([]byte, 8*count)
	cFromC(&ptrs[0], msgs, uintptr(len(ptrs)))
	out := cCalloc(uintptr(count), 16)
	if out == 0 {
		return pamBufErr
	}
	var given []uintptr
	fail := func() uintptr {
		for _, s := range given {
			cMemset(s, 0, uintptr(len(conv.password)))
			cFree(s)
		}
		cFree(out)
		return pamConvErr
	}
	for i := 0; i < count; i++ {
		m := uintptr(binary.LittleEndian.Uint64(ptrs[8*i:]))
		if m == 0 {
			return fail()
		}
		var hdr [16]byte
		cFromC(&hdr[0], m, 16)
		switch int32(binary.LittleEndian.Uint32(hdr[0:4])) {
		case pamPromptEchoOff:
			if conv.answered {
				conv.more = true
				return fail()
			}
			s := cString(conv.password)
			if s == 0 {
				return fail()
			}
			given = append(given, s)
			putPtr(out+uintptr(16*i), s)
			conv.answered = true
		case pamErrorMsg, pamTextInfo:
			addNote(uintptr(binary.LittleEndian.Uint64(hdr[8:16])))
		default:
			conv.more = true
			return fail()
		}
	}
	putPtr(resp, out)
	return pamSuccess
}

// putPtr writes the address v at the C address at.
func putPtr(at, v uintptr) {
	var cell [8]byte
	binary.LittleEndian.PutUint64(cell[:], uint64(v))
	cToC(at, &cell[0], 8)
}

// cString copies b to C memory with a final NUL (0 when out of memory).
func cString(b []byte) uintptr {
	p := cMalloc(uintptr(len(b) + 1))
	if p == 0 {
		return 0
	}
	if len(b) > 0 {
		cToC(p, &b[0], uintptr(len(b)))
	}
	var zero byte
	cToC(p+uintptr(len(b)), &zero, 1)
	return p
}

// goString copies the C string at p (at most 4 KiB of it).
func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	n := cStrlen(p)
	if n == 0 {
		return ""
	}
	if n > 4096 {
		n = 4096
	}
	buf := make([]byte, n)
	cFromC(&buf[0], p, n)
	return string(buf)
}

// cz is s with a final NUL, for a const char * argument.
func cz(s string) []byte { return append([]byte(s), 0) }

func check(req authproto.Request) authproto.Response {
	if os.Geteuid() != 0 {
		return authproto.Response{Result: authproto.ResultUnavailable, Message: "the helper runs only as root (the service's own user)"}
	}
	if err := load(); err != nil {
		return authproto.Response{Result: authproto.ResultUnavailable, Message: err.Error()}
	}
	if req.Service == "" || req.User == "" || len(req.Password) == 0 || hasNUL(req.Service) || hasNUL(req.User) || hasNULBytes(req.Password) ||
		hasNUL(req.RHost) || len(req.RHost) > 255 {
		return authproto.Response{Result: authproto.ResultRefused, Step: authproto.StepStart, Message: "empty name or password, or one with a NUL"}
	}
	conv.password = req.Password
	defer func() { conv.password = nil }()
	cv := cCalloc(1, 16)
	if cv == 0 {
		return authproto.Response{Result: authproto.ResultError, Step: authproto.StepStart, Message: "out of memory"}
	}
	defer cFree(cv)
	putPtr(cv, purego.NewCallback(converse))
	service, user := cz(req.Service), cz(req.User)
	var h uintptr
	rc := pamStart(&service[0], &user[0], cv, &h)
	if rc != pamSuccess || h == 0 {
		return authproto.Response{Result: authproto.ResultError, Step: authproto.StepStart, Code: int(rc), Message: goString(pamStrerror(0, rc))}
	}
	// Where the sign-in comes from, for pam_access's rules, pam_faillock and
	// the system's log (auth.log names rhost=), and a TTY name so rules can
	// tell the web sign-in from a console.
	for _, it := range []struct {
		item  int32
		value string
	}{{pamRHostItem, req.RHost}, {pamTTYItem, authproto.TTY}} {
		if it.value == "" {
			continue
		}
		v := cz(it.value)
		if rc := pamSetItem(h, it.item, &v[0]); rc != pamSuccess {
			msg := goString(pamStrerror(h, rc))
			pamEnd(h, rc)
			return authproto.Response{Result: authproto.ResultError, Step: authproto.StepStart, Code: int(rc), Message: "pam_set_item: " + msg}
		}
	}
	// Not PAM_SILENT: the modules' messages (an account locked, a password
	// expired) are kept for the access log; the conversation shows nothing.
	step := authproto.StepAuth
	rc = pamAuthenticate(h, pamDisallowNullAuthtok)
	if rc == pamSuccess {
		step = authproto.StepAccount
		rc = pamAcctMgmt(h, pamDisallowNullAuthtok)
	}
	if rc != pamSuccess {
		msg := goString(pamStrerror(h, rc))
		pamEnd(h, rc)
		if conv.more {
			step = authproto.StepConversation
		}
		return authproto.Response{Result: authproto.ResultRefused, Step: step, Code: int(rc), Message: msg, Notes: conv.notes}
	}
	name := req.User
	var item uintptr
	if pamGetItem(h, pamUserItem, &item) == pamSuccess && item != 0 {
		if s := goString(item); s != "" {
			name = s
		}
	}
	pamEnd(h, pamSuccess)
	r := authproto.Response{Result: authproto.ResultOK, User: name}
	if err := lookup(name, &r); err != nil {
		r.GroupsError = err.Error()
	}
	return r
}

func hasNUL(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 {
			return true
		}
	}
	return false
}

func hasNULBytes(b []byte) bool {
	for _, c := range b {
		if c == 0 {
			return true
		}
	}
	return false
}

// lookup fills in the account's own name, uid and groups through the
// system's account lookup (NSS: files, sss, winbind, ldap).
func lookup(name string, r *authproto.Response) error {
	cname := cz(name)
	pw := cGetpwnam(&cname[0])
	if pw == 0 {
		return errors.New("the account is not known to the system's account lookup (NSS)")
	}
	var ent [24]byte
	cFromC(&ent[0], pw, uintptr(len(ent)))
	own := goString(uintptr(binary.LittleEndian.Uint64(ent[0:8])))
	if own == "" {
		return errors.New("the account lookup gave no name")
	}
	r.User = own
	r.UID = binary.LittleEndian.Uint32(ent[16:20])
	gid := binary.LittleEndian.Uint32(ent[20:24])
	r.UserKnown = true
	user := cz(own)
	n := int32(64)
	for tries := 0; tries < 4; tries++ {
		gids := make([]uint32, n)
		got := n
		if cGetgrouplist(&user[0], gid, &gids[0], &got) >= 0 {
			if got < 0 || got > n {
				return errors.New("the group list is not valid")
			}
			r.GIDs = append(r.GIDs, gids[:got]...)
			for _, g := range gids[:got] {
				if gr := cGetgrgid(g); gr != 0 {
					var cell [8]byte
					cFromC(&cell[0], gr, 8)
					if s := goString(uintptr(binary.LittleEndian.Uint64(cell[:]))); s != "" {
						r.Groups = append(r.Groups, s)
					}
				}
			}
			return nil
		}
		if got <= n || got > 65536 {
			return fmt.Errorf("the group list cannot be read (%d groups)", got)
		}
		n = got
	}
	return errors.New("the group list kept growing while it was read")
}
