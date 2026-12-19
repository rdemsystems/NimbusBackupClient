//go:build !linux

package webui

// SystemFaillock is nil: pam_faillock is Linux's.
func SystemFaillock(func(string)) FaillockSource { return nil }
