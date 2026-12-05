package main

// The -pattern selection of restore, as the official client's --pattern. The
// rules live in pbscommon (restore_patterns.go), shared with the app and the
// text window.

import "pbscommon"

// selectEntry is one archive entry for selectByPatterns.
type selectEntry struct {
	path  string
	isDir bool
}

var (
	parsePatterns    = pbscommon.ParseRestorePatterns
	isLiteralPattern = pbscommon.IsLiteralRestorePattern
)

// selectByPatterns returns the archive paths to restore for the patterns
// (pbscommon.SelectByRestorePatterns).
func selectByPatterns(entries []selectEntry, pats []pbscommon.RestorePattern) []string {
	return pbscommon.SelectByRestorePatterns(restoreEntries(entries), pats)
}

func restoreEntries(entries []selectEntry) []pbscommon.RestoreEntry {
	out := make([]pbscommon.RestoreEntry, len(entries))
	for i, e := range entries {
		out[i] = pbscommon.RestoreEntry{Path: e.path, IsDir: e.isDir}
	}
	return out
}
