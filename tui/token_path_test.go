package tui

import "testing"

// With nothing installed, the token is looked for where the service would
// put it: /var/lib/salvanza on Linux (lower case), the Salvanza folder on
// Windows and macOS.
func TestTokenFolderName(t *testing.T) {
	for goos, want := range map[string]string{"linux": "salvanza", "freebsd": "salvanza", "windows": "Salvanza", "darwin": "Salvanza"} {
		if got := tokenFolderName(goos); got != want {
			t.Errorf("tokenFolderName(%q) = %q, want %q", goos, got, want)
		}
	}
}
