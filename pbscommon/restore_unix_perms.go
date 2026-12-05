package pbscommon

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// A Unix backup restored on Windows (GAP-7 of the restore matrix): Windows
// has no Unix owners or permission bits, and this client does not make up
// Windows ACLs from them. So that they are not lost, the restore writes them,
// in a form that puts them back, to a small shell script in the folder it
// restored into: copy the restored folder to a Unix system and run the
// script there as root, and every file, folder and link gets its recorded
// owner, group and mode again. The archive itself still holds them too: a
// restore of the same snapshot on Unix puts them back directly.

// UnixPermsScriptName is the script's name, in the top folder of the restore.
const UnixPermsScriptName = "unix-permissions.salvanza.sh"

// shQuote quotes s for a POSIX shell.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// UnixPermsWanted reports whether a restore of this archive on Windows keeps
// its owners and modes in the script: an archive made on Unix, which records
// real ones (meta, the backup's own meta file, may be nil).
func (pr *PXARReader) UnixPermsWanted(meta *BackupMeta) bool {
	if meta != nil && meta.OS == "windows" {
		return false
	}
	return !pr.RecordsNoPermissions()
}

// WriteUnixPermsScript writes the owners and modes of the entries a restore
// put back (files, as the extraction returned them) to UnixPermsScriptName in
// dest, the restore's top folder. Only entries below dest are listed, by
// their path relative to it. The caller writes it only for an archive made on
// Unix (UnixPermsWanted); entries restored with placeholder permissions
// (FixedPerms) are left out. It returns the script's path, or "" when there
// was nothing to write.
func WriteUnixPermsScript(dest, label string, files []PXARExtractedFile) (string, error) {
	type line struct {
		rel  string
		text string
	}
	var lines []line
	script := filepath.Join(dest, UnixPermsScriptName)
	for _, f := range files {
		if f.Skipped || f.FixedPerms || f.Path == "" || (f.RawMode == 0 && f.UID == 0 && f.GID == 0) {
			continue
		}
		rel, err := filepath.Rel(dest, f.Path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rel = filepath.ToSlash(rel)
		if rel == UnixPermsScriptName {
			return "", fmt.Errorf("the restore holds a file named %s itself: owners and permissions not written", UnixPermsScriptName)
		}
		link := f.Mode&os.ModeSymlink != 0 || f.LinkTarget != ""
		var b strings.Builder
		fmt.Fprintf(&b, "chown -h %d:%d %s\n", f.UID, f.GID, shQuote(rel))
		if !link {
			fmt.Fprintf(&b, "chmod %04o %s\n", f.RawMode&0o7777, shQuote(rel))
		}
		lines = append(lines, line{rel, b.String()})
	}
	if len(lines) == 0 {
		return "", nil
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].rel < lines[j].rel })
	var buf bytes.Buffer
	buf.WriteString("#!/bin/sh\n")
	buf.WriteString("# Owners and permissions of a Unix backup restored on Windows by Salvanza.\n")
	buf.WriteString("# Windows cannot hold them, so they are kept here. To put them back, copy\n")
	buf.WriteString("# this folder to a Unix system and run, as root, in the copy:\n")
	fmt.Fprintf(&buf, "#   sh %s\n", UnixPermsScriptName)
	if label != "" {
		fmt.Fprintf(&buf, "# Restored from: %s\n", strings.ReplaceAll(label, "\n", " "))
	}
	buf.WriteString("set -u\ncd \"$(dirname \"$0\")\" || exit 1\n")
	for _, l := range lines {
		buf.WriteString(l.text)
	}
	if err := os.WriteFile(OSPath(script), buf.Bytes(), 0o644); err != nil {
		return "", err
	}
	return script, nil
}
