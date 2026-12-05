package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPartTempPatternFitsLongNames(t *testing.T) {
	cases := []string{
		"short.txt",
		strings.Repeat("a", 231),
		strings.Repeat("a", 255),
		strings.Repeat("é", 127) + "a", // 255 bytes, cut must not split a character
		strings.Repeat("日", 85),        // 255 bytes of three byte characters
	}
	for _, base := range cases {
		p := PartTempPattern(base)
		full := strings.Replace(p, "*", "4294967295", 1)
		if len(full) > 255 {
			t.Errorf("%d byte name: temporary name is %d bytes", len(base), len(full))
		}
		if !utf8.ValidString(p) {
			t.Errorf("%d byte name: pattern is not valid UTF-8", len(base))
		}
		if len(base) <= maxTempBase && p != base+".proxmox-*.part" {
			t.Errorf("short name changed: %q", p)
		}
	}
}

func TestPartTempPatternCreatesFile(t *testing.T) {
	dir := t.TempDir()
	base := strings.Repeat("b", 255)
	f, err := os.CreateTemp(dir, PartTempPattern(base))
	if err != nil {
		t.Fatalf("CreateTemp for a 255 byte name: %v", err)
	}
	name := f.Name()
	f.Close()
	if err := os.Rename(name, filepath.Join(dir, base)); err != nil {
		t.Fatalf("rename into the 255 byte name: %v", err)
	}
}
