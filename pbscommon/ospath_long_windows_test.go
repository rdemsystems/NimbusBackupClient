//go:build windows

package pbscommon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// longName returns a path below base made of 60-character folder names, at
// least n bytes long.
func longName(base string, n int) string {
	p := base
	for i := 0; len(p) < n; i++ {
		p += `\` + strings.Repeat(string(rune('a'+i%26)), 60)
	}
	return p
}

// APIPath gives the \\?\ form from longPathFrom bytes on, and keeps OSPath's
// form for a short path.
func TestAPIPath(t *testing.T) {
	long := longName(`C:\data`, 300)
	long247 := `C:\` + strings.Repeat("x", 244) // 247 bytes
	long248 := long247 + "y"
	unc := longName(`\\server\share`, 300)
	for _, c := range [][2]string{
		{`C:\data\file.txt`, `C:\data\file.txt`},
		{``, ``},
		{long247, long247},
		{long248, `\\?\` + long248},
		{long, `\\?\` + long},
		{long + `\file.txt:note`, `\\?\` + long + `\file.txt:note`},
		{strings.ReplaceAll(long, `\`, `/`), `\\?\` + long},
		{long + `\.\x\..\file.txt`, `\\?\` + long + `\file.txt`},
		{unc, `\\?\UNC\` + unc[2:]},
		{`\\?\` + long, `\\?\` + long},
		{`\\?\UNC\` + unc[2:], `\\?\UNC\` + unc[2:]},
		{`\\.\` + long, `\\.\` + long},
		{`\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopy3` + long[2:], `\\?\GLOBALROOT\Device\HarddiskVolumeShadowCopy3` + long[2:]},
		// Short, but OSPath's reasons still apply.
		{`C:\data\nul.txt`, `\\?\C:\data\nul.txt`},
		{`C:\data\notes.`, `\\?\C:\data\notes.`},
		{`\\server\share\con\a`, `\\?\UNC\server\share\con\a`},
	} {
		if got := APIPath(c[0]); got != c[1] {
			t.Errorf("APIPath(%q) =\n  %q, want\n  %q", c[0], got, c[1])
		}
	}
	// OSPath itself is unchanged: a long path keeps the form people know (os
	// does its own long path handling).
	if got := OSPath(long); got != long {
		t.Errorf("OSPath of a long path = %q, want it unchanged", got)
	}
}

// A relative path counts the working folder it is looked up from, and comes
// back absolute.
func TestAPIPathRelative(t *testing.T) {
	wd := t.TempDir()
	// Not t.Chdir: it goes back by the name ".", which fails from a share.
	was, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(wd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(was) })
	vol := filepath.VolumeName(wd)
	// The \\?\ form of an absolute path: \\?\UNC\ for a share.
	prefixed := func(p string) string {
		if strings.HasPrefix(p, `\\`) {
			return `\\?\UNC\` + p[2:]
		}
		return `\\?\` + p
	}
	short := `a\b.txt`
	if got := APIPath(short); got != short {
		t.Errorf("APIPath(%q) = %q, want it unchanged", short, got)
	}
	// Short on its own, too long once the working folder is in front of it.
	if len(wd)+1 < longPathFrom {
		mid := strings.Repeat("m", longPathFrom-len(wd)-1)
		if got, want := APIPath(mid), prefixed(filepath.Join(wd, mid)); got != want {
			t.Errorf("APIPath(%d bytes, relative) = %q, want %q", len(mid), got, want)
		}
	}
	rel := longName("rel", 300)
	if got, want := APIPath(rel), prefixed(filepath.Join(wd, rel)); got != want {
		t.Errorf("APIPath(relative) = %q, want %q", got, want)
	}
	// Rooted without a drive: from the top of the working folder's drive.
	rooted := longName(`\top`, 300)
	if got, want := APIPath(rooted), prefixed(vol+rooted); got != want {
		t.Errorf("APIPath(%q) = %q, want %q", rooted, got, want)
	}
	if got, want := LongPath(`\top\x`), prefixed(vol+`\top\x`); got != want {
		t.Errorf("LongPath(rooted) = %q, want %q", got, want)
	}
	if got, want := LongPath(`x\y`), prefixed(filepath.Join(wd, `x\y`)); got != want {
		t.Errorf("LongPath(relative) = %q, want %q", got, want)
	}
}

// LongPath always gives the \\?\ form, cleaned.
func TestLongPath(t *testing.T) {
	long := longName(`D:\data`, 300)
	for _, c := range [][2]string{
		{`C:\data\file.txt`, `\\?\C:\data\file.txt`},
		{`C:/data/./x/../file.txt`, `\\?\C:\data\file.txt`},
		{`\\server\share\a`, `\\?\UNC\server\share\a`},
		{`//server/share/a`, `\\?\UNC\server\share\a`},
		{long, `\\?\` + long},
		{`\\?\C:\x`, `\\?\C:\x`},
		{`\\?\UNC\server\share\a`, `\\?\UNC\server\share\a`},
		{`\\.\C:`, `\\.\C:`},
		{``, ``},
	} {
		if got := LongPath(c[0]); got != c[1] {
			t.Errorf("LongPath(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

// A long path opens with the backup privilege's own open (CreateFile, which
// gets no help from Go): the open that failed on Windows builds before 15063.
func TestOpenBackupReadLongPath(t *testing.T) {
	root := t.TempDir()
	// Removed in the \\?\ form first: from a share on Windows 7 Go lists a
	// folder by its name, which fails for a long one.
	t.Cleanup(func() { _ = os.RemoveAll(LongPath(root)) })
	dir := longName(root, 300)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(f, []byte("long"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := openBackupRead(f)
	if err != nil {
		t.Fatalf("open %d characters: %v", len(f), err)
	}
	if h.Name() != f {
		t.Errorf("the file's name is %q, want the path as given", h.Name())
	}
	h.Close()
	ents, err := readDirBackup(dir)
	if err != nil || len(ents) != 1 {
		t.Errorf("folder lists %d entries, %v; want 1", len(ents), err)
	}
	_, err = openBackupRead(filepath.Join(dir, "missing.txt"))
	if pe, ok := err.(*os.PathError); !ok || strings.HasPrefix(pe.Path, `\\?\`) {
		t.Errorf("error for a missing file: %v; want the path as given", err)
	}
}
