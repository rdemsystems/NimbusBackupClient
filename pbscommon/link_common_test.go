package pbscommon

import "testing"

// A link made on Windows, restored on Linux or macOS: a relative target gets
// forward slashes, a full Windows path is left out with a reason.
func TestUnixTargetOfWindowsLink(t *testing.T) {
	for in, want := range map[string]string{
		`..\keep.txt`: "../keep.txt",
		`sub\dir`:     "sub/dir",
		`plain.txt`:   "plain.txt",
		`a/b`:         "a/b",
	} {
		got, ok, _ := unixTargetOfWindowsLink(in)
		if !ok || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{`C:\Users\Public`, `\\srv\share`, `\??\C:\x`, `\rooted`, `z:/x`} {
		if _, ok, why := unixTargetOfWindowsLink(in); ok || why == "" {
			t.Errorf("%q made, want left out with a reason", in)
		}
	}
}
