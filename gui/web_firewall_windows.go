//go:build service && windows

package main

// Windows Firewall through its COM API (HNetCfg.FwPolicy2, INetFwPolicy2 and
// INetFwRule over IDispatch): no netsh, no command line built from values.

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

// Windows Firewall's values (NET_FW_RULE_DIRECTION, NET_FW_ACTION,
// NET_FW_MODIFY_STATE).
const (
	fwDirectionIn    = 1
	fwActionAllow    = 1
	fwModifyStateOK  = 0
	coInitAlreadySet = 1 // S_FALSE from CoInitializeEx
)

// comFirewall is Windows Firewall.
type comFirewall struct{}

func systemFirewall() firewallAPI { return comFirewall{} }

// withPolicy runs f with the firewall's policy object, on a thread of its
// own with COM set up for it (and taken down after).
func withPolicy(f func(policy *ole.IDispatch) error) error {
	done := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
			var oe *ole.OleError
			if !errors.As(err, &oe) || oe.Code() != coInitAlreadySet {
				done <- fmt.Errorf("COM: %w", err)
				return
			}
		}
		defer ole.CoUninitialize()
		unknown, err := oleutil.CreateObject("HNetCfg.FwPolicy2")
		if err != nil {
			done <- fmt.Errorf("the firewall policy: %w", err)
			return
		}
		defer unknown.Release()
		policy, err := unknown.QueryInterface(ole.IID_IDispatch)
		if err != nil {
			done <- fmt.Errorf("the firewall policy: %w", err)
			return
		}
		defer policy.Release()
		done <- f(policy)
	}()
	return <-done
}

// withRules runs f with the policy's rules.
func withRules(policy *ole.IDispatch, f func(rules *ole.IDispatch) error) error {
	v, err := oleutil.GetProperty(policy, "Rules")
	if err != nil {
		return fmt.Errorf("the firewall rules: %w", err)
	}
	defer func() { _ = v.Clear() }()
	rules := v.ToIDispatch()
	if rules == nil {
		return errors.New("the firewall rules: none returned")
	}
	return f(rules)
}

// property reads a property's value (nil for an empty one).
func property(d *ole.IDispatch, name string, params ...interface{}) (interface{}, error) {
	v, err := oleutil.GetProperty(d, name, params...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = v.Clear() }()
	return v.Value(), nil
}

func propString(d *ole.IDispatch, name string) string {
	v, err := property(d, name)
	if err != nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

func propInt(d *ole.IDispatch, name string, params ...interface{}) int64 {
	v, err := property(d, name, params...)
	if err != nil {
		return 0
	}
	switch n := v.(type) {
	case int8:
		return int64(n)
	case int16:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case uint8:
		return int64(n)
	case uint16:
		return int64(n)
	case uint32:
		return int64(n)
	case int:
		return int64(n)
	}
	return 0
}

func propBool(d *ole.IDispatch, name string, params ...interface{}) bool {
	v, err := property(d, name, params...)
	if err != nil {
		return false
	}
	b, _ := v.(bool)
	return b
}

func (comFirewall) Rules(name string) ([]fwRule, error) {
	var out []fwRule
	err := withPolicy(func(policy *ole.IDispatch) error {
		return withRules(policy, func(rules *ole.IDispatch) error {
			return oleutil.ForEach(rules, func(v *ole.VARIANT) error {
				defer func() { _ = v.Clear() }()
				r := v.ToIDispatch()
				if r == nil {
					return nil
				}
				n := propString(r, "Name")
				if !strings.EqualFold(n, name) {
					return nil
				}
				out = append(out, fwRule{
					Name: n, Description: propString(r, "Description"), Grouping: propString(r, "Grouping"),
					Program: propString(r, "ApplicationName"), Ports: propString(r, "LocalPorts"),
					Protocol: int(propInt(r, "Protocol")), Inbound: propInt(r, "Direction") == fwDirectionIn,
					Allow: propInt(r, "Action") == fwActionAllow, Enabled: propBool(r, "Enabled"),
					Profiles: int32(propInt(r, "Profiles")),
				})
				return nil
			})
		})
	})
	return out, err
}

func (comFirewall) Add(r fwRule) error {
	return withPolicy(func(policy *ole.IDispatch) error {
		unknown, err := oleutil.CreateObject("HNetCfg.FWRule")
		if err != nil {
			return fmt.Errorf("a new rule: %w", err)
		}
		defer unknown.Release()
		rule, err := unknown.QueryInterface(ole.IID_IDispatch)
		if err != nil {
			return fmt.Errorf("a new rule: %w", err)
		}
		defer rule.Release()
		dir, action := int32(2), int32(0)
		if r.Inbound {
			dir = fwDirectionIn
		}
		if r.Allow {
			action = fwActionAllow
		}
		// Protocol before the ports, which need it.
		for _, p := range []struct {
			name  string
			value interface{}
		}{
			{"Name", r.Name}, {"Description", r.Description}, {"Grouping", r.Grouping}, {"ApplicationName", r.Program},
			{"Protocol", int32(r.Protocol)}, {"LocalPorts", r.Ports}, {"Direction", dir}, {"Action", action},
			{"Profiles", r.Profiles}, {"Enabled", r.Enabled},
		} {
			v, err := oleutil.PutProperty(rule, p.name, p.value)
			if err != nil {
				return fmt.Errorf("the rule's %s: %w", p.name, err)
			}
			_ = v.Clear()
		}
		return withRules(policy, func(rules *ole.IDispatch) error {
			v, err := oleutil.CallMethod(rules, "Add", rule)
			if err != nil {
				return err
			}
			_ = v.Clear()
			return nil
		})
	})
}

func (comFirewall) Remove(name string) error {
	return withPolicy(func(policy *ole.IDispatch) error {
		return withRules(policy, func(rules *ole.IDispatch) error {
			v, err := oleutil.CallMethod(rules, "Remove", name)
			if err != nil {
				return err
			}
			_ = v.Clear()
			return nil
		})
	})
}

func (comFirewall) State() (fwState, error) {
	var s fwState
	err := withPolicy(func(policy *ole.IDispatch) error {
		s.Profiles = int32(propInt(policy, "CurrentProfileTypes"))
		for _, bit := range []int32{fwProfileDomain, fwProfilePrivate, fwProfilePublic} {
			if s.Profiles&bit == 0 {
				continue
			}
			if propBool(policy, "FirewallEnabled", bit) {
				s.Enabled = true
				if propBool(policy, "BlockAllInboundTraffic", bit) {
					s.BlockAllInbound = true
				}
			}
		}
		// GP_OVERRIDE: a rule added to the current profile does not take
		// effect, the group policy rules; INBOUND_BLOCKED: no inbound rule
		// does.
		if m, err := property(policy, "LocalPolicyModifyState"); err == nil {
			if n, ok := m.(int32); ok && n != fwModifyStateOK {
				s.LocalRulesIgnored = true
			}
		}
		return nil
	})
	return s, err
}
