//go:build !windows

package api

// MirrorWebSettings does nothing off Windows: only the Windows installer
// reads the mirror (webmirror_windows.go).
func MirrorWebSettings(string, WebSettings) error { return nil }

// ReadWebMirror: there is no mirror off Windows.
func ReadWebMirror(string) (enabled, network, ok bool) { return false, false, false }
