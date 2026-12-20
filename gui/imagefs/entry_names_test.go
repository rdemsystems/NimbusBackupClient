package imagefs

import "testing"

// Names a crafted volume can hold (NTFS: any UTF-16 but NUL, read as is; ext:
// any bytes but / and NUL; FAT long names: UTF-16 as written) are refused
// when they could lead out of the folder restored to.
func TestUnsafeEntryPath(t *testing.T) {
	for _, c := range []struct {
		path           string
		windows, other bool // refused on Windows, elsewhere
	}{
		{"Documents/a.txt", false, false},
		{"Documents/a b.txt", false, false},
		{"..", true, true},
		{"../Windows/System32/x.dll", true, true},
		{"Documents/../../x", true, true},
		{"Documents/./x", true, true},
		{"Documents//x", true, true},
		{"", true, true},
		{"a\x00b", true, true},
		// NTFS or FAT: a backslash in a name is a folder separator on Windows.
		{`..\..\Windows\System32\x.dll`, true, false},
		{`Documents\x`, true, false},
		// A drive or a stream.
		{"C:", true, false},
		{"Documents/a.txt:evil", true, false},
	} {
		if got := unsafeEntryPathFor(c.path, true) != ""; got != c.windows {
			t.Errorf("Windows %q: refused %v", c.path, got)
		}
		if got := unsafeEntryPathFor(c.path, false) != ""; got != c.other {
			t.Errorf("other %q: refused %v", c.path, got)
		}
	}
}
