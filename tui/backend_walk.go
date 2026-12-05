package tui

import (
	"fmt"
	"strings"
)

// DryRunFolder is what a dry run of one folder of a set found, as the
// service's DryRunBackupSet sends it (the app's gui/walk_job.go).
type DryRunFolder struct {
	Folder   string   `json:"folder"`
	Error    string   `json:"error,omitempty"`
	Files    int      `json:"files"`
	Folders  int      `json:"folders"`
	Bytes    int64    `json:"bytes"`
	Skipped  []string `json:"skipped,omitempty"`
	Excluded []string `json:"excluded,omitempty"`
	More     int      `json:"more,omitempty"`
}

func (b *serviceBackend) DryRunSet(doc map[string]interface{}) ([]DryRunFolder, error) {
	var out []DryRunFolder
	err := b.c.Call("DryRunBackupSet", &out, doc)
	return out, err
}

// The demo computer's folders hold a few made-up files.
func (d *demoBackend) DryRunSet(doc map[string]interface{}) ([]DryRunFolder, error) {
	var out []DryRunFolder
	for _, dir := range strList(doc, "backupDirs") {
		f := DryRunFolder{Folder: dir, Files: 12, Folders: 3, Bytes: 4 << 20}
		if !boolean(doc, "allFileSystems") {
			f.Skipped = []string{"Mount point of another file system, contents not backed up: " + strings.TrimSuffix(dir, "/") + "/mnt"}
		}
		out = append(out, f)
	}
	return out, nil
}

// dryRunText is a dry run's result as the window shows it.
func dryRunText(folders []DryRunFolder) string {
	var b strings.Builder
	for _, f := range folders {
		if f.Error != "" {
			fmt.Fprintf(&b, "%s: %s\n", f.Folder, f.Error)
			continue
		}
		fmt.Fprintf(&b, "%s: %d files, %d folders, %s\n", f.Folder, f.Files, f.Folders, humanBytes(f.Bytes))
		for _, s := range f.Skipped {
			fmt.Fprintf(&b, "  Not backed up: %s\n", s)
		}
		for _, s := range f.Excluded {
			fmt.Fprintf(&b, "  Left out: %s\n", s)
		}
		if f.More > 0 {
			fmt.Fprintf(&b, "  and %d more\n", f.More)
		}
	}
	b.WriteString("\nDry run: no file contents were read and nothing was uploaded.")
	return b.String()
}

func humanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
