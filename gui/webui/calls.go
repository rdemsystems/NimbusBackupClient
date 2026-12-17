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

// ErrNotAllowed is a method that is not on the allow list.
var ErrNotAllowed = errors.New("not available in the web interface")

// Dispatcher runs the page's calls (window.go.main.App.X(...)) on the
// service's own App, as the desktop app's Wails bindings do: only the
// methods on its allow list, each either a stand-in (special) or the
// target's exported method of that name, called by reflection with the
// arguments decoded to its parameter types.
type Dispatcher struct {
	target  reflect.Value
	special map[string]CallFunc
	names   []string
	// Log, if set, is told of a call that panicked.
	Log func(string)
}

// NewDispatcher allows names on target. A name must have a stand-in in
// special or be an exported method of target; NewDispatcher fails otherwise,
// so a typo or a method missing from this build is found at once.
func NewDispatcher(target any, names []string, special map[string]CallFunc) (*Dispatcher, error) {
	d := &Dispatcher{target: reflect.ValueOf(target), special: map[string]CallFunc{}}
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
	if !d.Allowed(name) {
		return nil, ErrNotAllowed
	}
	defer func() {
		if r := recover(); r != nil {
			if d.Log != nil {
				d.Log(fmt.Sprintf("web interface: %s panicked: %v", name, r))
			}
			out, err = nil, fmt.Errorf("%s failed: internal error", name)
		}
	}()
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
