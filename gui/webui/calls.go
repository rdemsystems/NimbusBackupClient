package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
)

// CallFunc runs one call of the page with its JSON arguments.
type CallFunc func(args []json.RawMessage) (any, error)

// CallerFunc is a call that needs to know who makes it: it may ask for the
// password again (Caller.Confirm) and write to the access log.
type CallerFunc func(c *Caller, args []json.RawMessage) (any, error)

// ErrNotAllowed is a method that is not on the allow list.
var ErrNotAllowed = errors.New("not available in the web interface")

// ConfirmError is a call that needs the password typed again, or whose
// password was refused: the page asks for it and sends the call again.
type ConfirmError struct {
	Message string
	// Why says what the password is asked for, shown with the box ("" for
	// a Backup Set's commands, which the page explains itself).
	Why string
	// Unavailable: the password could not be checked on this computer at
	// all (UnavailableError), rather than refused.
	Unavailable bool
}

func (e *ConfirmError) Error() string { return e.Message }

// confirmNeeded is the answer to a call that came without the password.
const confirmNeeded = "Type your password again to make this change."

// Caller is the signed in person making one call.
type Caller struct {
	Account, IP, UserAgent string
	// SID is the account's Windows SID, from the logon token of its sign-in
	// ("" for other sign-ins).
	SID string
	// Admin: the session is an administrator's (Session.Admin). What changes
	// files on this computer from the page is refused otherwise.
	Admin bool
	// System: the account was signed in by this computer's own accounts (the
	// "system" sign-in), so its name is an account of this computer; false
	// for the web password and a directory sign-in.
	System bool
	// confirm checks the password sent with this call (once) and returns it.
	confirm   func() (string, error)
	confirmed bool
	// typed is the password typed again for this call, once confirmed: kept
	// for the call only, so Log can take it out of what it writes.
	typed string
	log   *AccessLog
}

// NewCaller is a Caller whose password check is confirm (nil: never
// confirmed; it returns the password it accepted), logging to log; for
// tests of a CallerFunc. It is an administrator's (set Admin to false for
// another account).
func NewCaller(account, ip string, confirm func() (string, error), log *AccessLog) *Caller {
	return &Caller{Account: account, IP: ip, Admin: true, confirm: confirm, log: log}
}

// Confirm checks the password the page sent with this call, with the same
// limits and lockout as signing in. It holds for this one call only: the
// next call needs it again.
func (c *Caller) Confirm() error {
	if c == nil || c.confirm == nil {
		return &ConfirmError{Message: confirmNeeded}
	}
	if c.confirmed {
		return nil
	}
	pw, err := c.confirm()
	if err != nil {
		return err
	}
	c.confirmed, c.typed = true, pw
	return nil
}

// ConfirmFor is Confirm for a change other than a Backup Set's commands:
// why says what it does, and the page shows it with the password box.
func (c *Caller) ConfirmFor(why string) error {
	err := c.Confirm()
	var ce *ConfirmError
	if errors.As(err, &ce) {
		return &ConfirmError{Message: ce.Message, Why: why}
	}
	return err
}

// Log writes an event of this caller to the access log, with fields as
// AccessLog.Log takes them; the password typed again for this call is taken
// out of them too.
func (c *Caller) Log(event, detail string, fields ...string) {
	if c == nil {
		return
	}
	var extra []string
	if c.typed != "" {
		extra = []string{c.typed}
	}
	c.log.logScrubbed(extra, event, c.Account, c.IP, c.UserAgent, detail, fields...)
}

// Dispatcher runs the page's calls (window.go.main.App.X(...)) on the
// service's own App, as the desktop app's Wails bindings do: only the
// methods on its allow list, each either a stand-in (special) or the
// target's exported method of that name, called by reflection with the
// arguments decoded to its parameter types.
type Dispatcher struct {
	target  reflect.Value
	special map[string]CallFunc
	callers map[string]CallerFunc
	names   []string
	// Log, if set, is told of a call that panicked.
	Log func(string)
	// Gate, if set, is asked before every call (its CallerFunc, stand-in or
	// method): an error refuses the call.
	Gate func(c *Caller, name string) error
}

// NewDispatcher allows names on target. A name must have a stand-in in
// special or be an exported method of target; NewDispatcher fails otherwise,
// so a typo or a method missing from this build is found at once.
func NewDispatcher(target any, names []string, special map[string]CallFunc) (*Dispatcher, error) {
	d := &Dispatcher{target: reflect.ValueOf(target), special: map[string]CallFunc{}, callers: map[string]CallerFunc{}}
	seen := map[string]bool{}
	var missing []string
	for _, n := range names {
		if seen[n] {
			continue
		}
		seen[n] = true
		if f, ok := special[n]; ok {
			d.special[n] = f
		} else if !d.target.IsValid() || !d.target.MethodByName(n).IsValid() {
			missing = append(missing, n)
			continue
		}
		d.names = append(d.names, n)
	}
	sort.Strings(d.names)
	if len(missing) > 0 {
		return d, fmt.Errorf("web interface: no method for %v", missing)
	}
	return d, nil
}

// SetCallerFunc makes the allowed call name a CallerFunc, which wins over
// its stand-in or method.
func (d *Dispatcher) SetCallerFunc(name string, f CallerFunc) error {
	if !d.Allowed(name) {
		return fmt.Errorf("web interface: %s is not on the list", name)
	}
	d.callers[name] = f
	return nil
}

// Names is the allow list, sorted.
func (d *Dispatcher) Names() []string { return append([]string(nil), d.names...) }

// Allowed reports whether name may be called.
func (d *Dispatcher) Allowed(name string) bool {
	i := sort.SearchStrings(d.names, name)
	return i < len(d.names) && d.names[i] == name
}

// Call runs name with args (the JSON array the page sent, one element per
// argument). The method's last result, if an error, becomes the error; its
// first other result is the answer.
func (d *Dispatcher) Call(name string, args []json.RawMessage) (out any, err error) {
	return d.CallAs(nil, name, args)
}

// CallAs is Call made by c (nil: nobody, so a call that needs the password
// again is refused).
func (d *Dispatcher) CallAs(c *Caller, name string, args []json.RawMessage) (out any, err error) {
	if !d.Allowed(name) {
		return nil, ErrNotAllowed
	}
	if d.Gate != nil {
		if err := d.Gate(c, name); err != nil {
			return nil, err
		}
	}
	defer func() {
		if r := recover(); r != nil {
			if d.Log != nil {
				d.Log(fmt.Sprintf("web interface: %s panicked: %v", name, r))
			}
			out, err = nil, fmt.Errorf("%s failed: internal error", name)
		}
	}()
	if f, ok := d.callers[name]; ok {
		return f(c, args)
	}
	if f, ok := d.special[name]; ok {
		return f(args)
	}
	m := d.target.MethodByName(name)
	t := m.Type()
	if t.IsVariadic() || len(args) != t.NumIn() {
		return nil, fmt.Errorf("%s takes %d arguments, got %d", name, t.NumIn(), len(args))
	}
	in := make([]reflect.Value, len(args))
	for i := range args {
		v := reflect.New(t.In(i))
		if err := json.Unmarshal(args[i], v.Interface()); err != nil {
			return nil, fmt.Errorf("%s argument %d: %w", name, i+1, err)
		}
		in[i] = v.Elem()
	}
	res := m.Call(in)
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if n := len(res); n > 0 && t.Out(n-1) == errType {
		if e := res[n-1]; !e.IsNil() {
			return nil, e.Interface().(error)
		}
		res = res[:n-1]
	}
	if len(res) == 0 {
		return nil, nil
	}
	return res[0].Interface(), nil
}
