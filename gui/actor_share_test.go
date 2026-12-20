package main

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

// A path in a message reads as it was typed (no doubled backslashes); only
// one with a control character or invalid UTF-8 is quoted Go's way.
func TestQuotePath(t *testing.T) {
	for in, want := range map[string]string{
		`\\nas\share\x`: `"\\nas\share\x"`,
		`C:\Restore`:    `"C:\Restore"`,
		"/srv/a b":      `"/srv/a b"`,
		"C:\\a\nb":      `"C:\\a\nb"`,
		"\xff":          `"\xff"`,
	} {
		if got := quotePath(in); got != want {
			t.Errorf("quotePath(%q) = %s, want %s", in, got, want)
		}
	}
}

// A network share from the web page: only on a server with a saved login,
// the server compared as written (capitals aside), decided from the text
// alone, before anything reaches the network.
func TestWebShareSavedLoginOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("network share paths (\\\\server\\share) are Windows paths")
	}
	oldLogin, oldConnect, oldUse := webShareLogin, shareConnect, useShareLogins
	defer func() { webShareLogin, shareConnect, useShareLogins = oldLogin, oldConnect, oldUse }()
	asked := map[string]int{}
	webShareLogin = func(server string) (string, bool) {
		asked[server]++
		return "backup", shareKey(server) == "nas"
	}
	// Nothing may connect while the paths are checked.
	useShareLogins = true
	shareConnect = func(root, user, pass string) error {
		t.Fatalf("connected to %s while checking paths", root)
		return nil
	}
	good := []string{
		`\\nas\share\Restore`, `\\NAS\Share\Restore`, `\\nas\share`, `\\nas\share\`, `//nas/share/Restore`,
		`\/nas\share\x`, `\\nas\share2\x`, `\\nas\c$\x`, `\\nas\share\a b\c`,
	}
	for _, p := range good {
		if err := checkWebPath(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
	}
	type badCase struct{ path, why string }
	bad := []badCase{
		{`\\nas2\share\x`, "no network share login is saved"},
		{`\\192.168.0.5\share\x`, "no network share login is saved"}, // the same computer by address: another server
		{`\\nas.example.lan\share\x`, "no network share login is saved"},
		{`\\nas.\share\x`, "no network share login is saved"},
		{`\\?\UNC\nas\share\x`, "device path"},
		{`//?/UNC/nas/share/x`, "device path"},
		{`\\.\UNC\nas\share`, "device path"},
		{`\\nas`, "not a full network share path"},
		{`\\nas\`, "not a full network share path"},
		{`\\\share`, "not a full network share path"},
		{`\\nas\\share`, "not a full network share path"},
		{`\\nas\share\..\other`, `".."`},
		{`\\nas\share\x\..`, `".."`},
		{`\\nas\IPC$`, "not a folder"},
		{`\\nas\ipc$\x`, "not a folder"},
		{`\\nas\share\x:stream`, "not a valid network share path"},
		{`\\nas:445\share`, "not a valid network share path"},
		{`\\nas \share`, "not a valid network share path"},
		{`\\nas\share\a*b`, "not a valid network share path"},
		{"\\\\nas\\share\\a\x00b", "control character"},
		// NT and device forms Windows hands on as they are (second review):
		{`\??\UNC\nas\share\x`, "device path"},
		{`\??\UNC\evil\share\x`, "device path"},
		{`/??/UNC/nas/share/x`, "device path"},
		{`\??\C:\x`, "device path"},
		{`\??\GLOBALROOT\Device\Mup\nas\share`, "device path"},
		{`\\?\GLOBALROOT\Device\Mup\nas\share`, "device path"},
		{`\\?\C:\x`, "device path"},
		{`\\.\C:\x`, "device path"},
		{`\\.\PhysicalDrive0`, "device path"},
		{`\\.`, "device path"},
		{`\\??\UNC\nas\share`, "device path"},
		{`\Device\Mup\nas\share\x`, "not a full path"},
		{`\Windows\x`, "not a full path"},
		{`C:x`, "not a full path"},
		{`C:`, "not a full path"},
		{`1:\x`, "not a full path"},
		{`C:\x:stream`, "':' after the drive"},
		// Server names: ASCII only (no Unicode case folding), no IPv6 literal.
		{"\\\\\u212aas\\share\\x", "not a valid network share path"},
		{`\\[fe80::1]\share`, "not a valid network share path"},
	}
	for _, c := range bad {
		err := checkWebPath(c.path)
		if err == nil {
			t.Errorf("%q accepted", c.path)
			continue
		}
		if !strings.Contains(err.Error(), c.why) {
			t.Errorf("%q: %v (want %q)", c.path, err, c.why)
		}
	}
	if err := checkWebPath(`\\nas2\share\x`); !errors.Is(err, errWebShare) {
		t.Errorf("unsaved server: %v is not errWebShare", err)
	}
	// With no saved logins at all (webShareLogin nil) every share is refused.
	webShareLogin = nil
	if err := checkWebPath(`\\nas\share\x`); !errors.Is(err, errWebShare) {
		t.Errorf("no logins: %v", err)
	}
}

// shareServerRoot: \\server alone (Windows) lists that server's shares.
func TestShareServerRoot(t *testing.T) {
	cases := map[string]string{`\\nas`: "nas", `\\nas\`: "nas", `//nas/`: "nas", `\\nas\share`: "", `\\`: "", `C:\`: "", `\\n a s`: "", `\\.`: ""}
	for p, want := range cases {
		got, ok := shareServerRoot(p)
		if runtime.GOOS != "windows" {
			if ok {
				t.Errorf("%q: a server root outside Windows", p)
			}
			continue
		}
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", p, got, ok, want)
		}
	}
}
