package api

// Debug logging: one setting of the service, the key "debug" of its
// config.json, which every way of turning it on changes (the app's
// Preferences, the text window, salvanza-cli debug, and the environment
// variable SALVANZA_DEBUG for a container). While it is on the service's
// logs get lines marked [DEBUG] with the detail a tester needs to report a
// problem; it turns itself off at the time set.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DebugEnv is the environment variable that turns debug logging on for as
// long as it is set (to 1, true, on or yes), whatever the setting says.
const DebugEnv = "SALVANZA_DEBUG"

// DefaultDebugFor is how long debug logging stays on when no time is given.
const DefaultDebugFor = 7 * 24 * time.Hour

// DebugSettings is the stored setting.
type DebugSettings struct {
	On bool `json:"on"`
	// Until is when it turns itself off (RFC 3339); empty while On means
	// until it is turned off.
	Until string `json:"until,omitempty"`
	// Since is when it was turned on (RFC 3339), for the status.
	Since string `json:"since,omitempty"`
}

// DebugStatus is the state GetDebugLogging and SetDebugLogging return.
type DebugStatus struct {
	// Active: debug lines are written now (the setting, or the environment).
	Active bool `json:"active"`
	// Setting is the stored setting.
	Setting DebugSettings `json:"setting"`
	// Env: SALVANZA_DEBUG is set in the service's environment.
	Env bool `json:"env"`
}

// UntilTime is when the setting turns itself off; ok is false for none.
func (d DebugSettings) UntilTime() (t time.Time, ok bool) {
	if d.Until == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, d.Until)
	if err != nil {
		// A hand-edited time that cannot be read: treat it as passed, the
		// safe side for a setting that makes the logs longer.
		return time.Unix(0, 0), true
	}
	return t, true
}

// ActiveAt reports whether the setting has debug logging on at now.
func (d DebugSettings) ActiveAt(now time.Time) bool {
	if !d.On {
		return false
	}
	t, ok := d.UntilTime()
	return !ok || now.Before(t)
}

// NewDebugSettings is the setting turned on (for d, or until turned off when
// d is 0) or off, at now.
func NewDebugSettings(on bool, d time.Duration, now time.Time) DebugSettings {
	if !on {
		return DebugSettings{}
	}
	s := DebugSettings{On: true, Since: now.UTC().Format(time.RFC3339)}
	if d > 0 {
		s.Until = now.Add(d).UTC().Format(time.RFC3339)
	}
	return s
}

// ParseDebugFor reads how long debug logging stays on: 1d, 7d, 30d (any
// number of days), a Go duration such as 90m or 2h, or "forever" (or 0) for
// until it is turned off, which is returned as 0.
func ParseDebugFor(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "":
		return DefaultDebugFor, nil
	case "forever", "0":
		return 0, nil
	}
	if strings.HasSuffix(s, "d") {
		n, err := strconv.Atoi(strings.TrimSuffix(s, "d"))
		if err != nil || n < 1 || n > 3650 {
			return 0, fmt.Errorf("%q is not a number of days (1d to 3650d)", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Minute {
		return 0, fmt.Errorf("%q is not a time such as 1d, 7d, 30d, 2h, 30m or forever", s)
	}
	return d, nil
}

// DebugFromEnv reports whether a value of SALVANZA_DEBUG turns debug
// logging on.
func DebugFromEnv(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// ReadDebugSettingsFile reads the setting from a config.json (none there:
// off).
func ReadDebugSettingsFile(path string) (DebugSettings, error) {
	var d DebugSettings
	raw, err := readConfigObject(path)
	if err != nil {
		return d, err
	}
	if v, ok := raw["debug"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &d); err != nil {
			return d, fmt.Errorf("the debug setting in %s cannot be read: %w", path, err)
		}
	}
	return d, nil
}

// EditDebugSettingsFile changes the setting in a config.json, every other
// setting kept as it is, for a service that is not running (it reads the
// file when it starts). The file is replaced in one step.
func EditDebugSettingsFile(path string, change func(*DebugSettings)) (DebugSettings, error) {
	raw, err := readConfigObject(path)
	if err != nil {
		return DebugSettings{}, err
	}
	var d DebugSettings
	if v, ok := raw["debug"]; ok && string(v) != "null" {
		_ = json.Unmarshal(v, &d) // a setting that cannot be read is replaced
	}
	change(&d)
	if d.On {
		b, err := json.Marshal(d)
		if err != nil {
			return d, err
		}
		raw["debug"] = b
	} else {
		delete(raw, "debug")
	}
	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return d, err
	}
	return d, writeFileReplacing(path, data)
}

// readConfigObject reads config.json as its keys; a file that is not there
// is an empty one, but its folder must be.
func readConfigObject(path string) (map[string]json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	data, err := os.ReadFile(path) // #nosec G304 -- the service's own settings file
	if errors.Is(err, os.ErrNotExist) {
		if _, derr := os.Stat(filepath.Dir(path)); derr != nil {
			return nil, fmt.Errorf("the service's settings folder %s is not there: is the service installed? (%w)", filepath.Dir(path), derr)
		}
		return raw, nil
	}
	if err != nil {
		return nil, err
	}
	data = []byte(strings.TrimPrefix(string(data), "\xef\xbb\xbf")) // a BOM
	if len(strings.TrimSpace(string(data))) == 0 {
		return raw, nil
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s cannot be read: %w", path, err)
	}
	return raw, nil
}

// writeFileReplacing writes data to a new file beside path and renames it
// over path (owner only), so a stop half way leaves the old file whole.
func writeFileReplacing(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	// The file's mode, owner and group as they were (a new one: the
	// service's own, 0600), so the service still reads it.
	if err := keepFileOwner(tmp, path); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// GetDebugLogging asks the service for its debug logging state.
func (c *Client) GetDebugLogging() (*DebugStatus, error) {
	var st DebugStatus
	if err := c.Call("GetDebugLogging", &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SetDebugLogging turns the service's debug logging on (for seconds, or
// until turned off when 0) or off, and returns the new state.
func (c *Client) SetDebugLogging(on bool, seconds int64) (*DebugStatus, error) {
	var st DebugStatus
	if err := c.Call("SetDebugLogging", &st, on, seconds); err != nil {
		return nil, err
	}
	return &st, nil
}
