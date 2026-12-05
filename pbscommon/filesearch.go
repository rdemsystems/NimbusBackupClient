package pbscommon

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The file search across snapshots, shared by the desktop app (gui) and the
// text window (tui). What differs between them is where a snapshot's file list
// comes from (the app keeps a local listing cache, the window reads the
// snapshot's catalog), so the search loop takes a SearchSource and everything
// else (match modes, wildcards, the date range, the result cap, the origin
// path of a hit) is here, once.

// MaxSearchHits caps how many matches a search collects before it stops, so a
// loose query (such as ".") cannot flood a screen or exhaust memory.
const MaxSearchHits = 5000

// SearchMatchMode selects how a query is read.
type SearchMatchMode string

const (
	// SearchModeName matches a case-insensitive substring against the file's
	// base name (the last path segment). The default.
	SearchModeName SearchMatchMode = "name"
	// SearchModeRegex matches a Go regular expression against the base name.
	// Case-insensitive by default; add (?-i) to the pattern for case-sensitive.
	SearchModeRegex SearchMatchMode = "regex"
	// SearchModePath matches a case-insensitive substring against the whole
	// archive-relative path (folders included).
	SearchModePath SearchMatchMode = "path"
)

// SearchEntry is a file or folder inside a snapshot.
type SearchEntry struct {
	Path    string `json:"path"`
	IsDir   bool   `json:"is_dir"`
	Size    uint64 `json:"size"`
	ModTime int64  `json:"mtime"`
}

// SearchHit is a single matching entry found in a snapshot.
type SearchHit struct {
	BackupType   string `json:"backup_type,omitempty"`
	BackupID     string `json:"backup_id"`
	SnapshotTime int64  `json:"snapshot_time"` // unix seconds
	Path         string `json:"path"`          // archive-relative, forward slashes
	OriginPath   string `json:"origin_path"`   // reconstructed absolute origin, "" if no meta
	IsDir        bool   `json:"is_dir"`
	Size         uint64 `json:"size"`
	ModTime      int64  `json:"mtime"`
	FromCache    bool   `json:"from_cache"`
}

// SearchResult bundles the matches with a summary of what was (and was not)
// scanned, so a screen can warn when the results may be incomplete.
type SearchResult struct {
	Hits               []SearchHit `json:"hits"`
	SnapshotsInRange   int         `json:"snapshots_in_range"` // snapshots within the From/To period; 0 means widen the dates
	SnapshotsSearched  int         `json:"snapshots_searched"`
	SnapshotsSkipped   int         `json:"snapshots_skipped"` // not listed yet and assembling is off, or failed
	SnapshotsAssembled int         `json:"snapshots_assembled"`
	Truncated          bool        `json:"truncated"` // hit MaxSearchHits
	Cancelled          bool        `json:"cancelled"`
}

// SearchSnapshot names one snapshot to search.
type SearchSnapshot struct {
	BackupType string
	BackupID   string
	Time       time.Time
}

// SearchTree is a snapshot's file list with its meta sidecar (nil if none).
type SearchTree struct {
	Entries []SearchEntry
	Meta    *BackupMeta
}

// SearchSource is where a search gets its snapshots and their file lists.
type SearchSource interface {
	// Snapshots lists the snapshots whose backup-id contains hostPrefix (all
	// when empty), so the split parts of a host are searched together.
	Snapshots(hostPrefix string) ([]SearchSnapshot, error)
	// Cached returns the file list when it is available cheaply (a local
	// listing cache, a snapshot's catalog), false when it is not.
	Cached(s SearchSnapshot) (*SearchTree, bool)
	// Assemble builds the file list the slow way (downloads and reads the
	// archive). It is only called when the search asks to assemble missing ones.
	Assemble(s SearchSnapshot) (*SearchTree, error)
}

// SearchParams is one search.
type SearchParams struct {
	HostPrefix      string
	Query           string
	Mode            SearchMatchMode
	From, To        time.Time // inclusive; zero is open
	AssembleMissing bool

	OnProgress func(percent float64, message string)
	// Cancelled says the user stopped the search; checked between snapshots.
	Cancelled func() bool
	// Fatal says an error from the source ends the whole search instead of
	// skipping that snapshot (for example a key that needs its passphrase).
	Fatal func(error) bool
	// Log receives one line per notable event; may be nil.
	Log func(string)
}

// EntryMatcher reports whether an archive entry matches the query.
type EntryMatcher func(path string) bool

// HasGlob reports whether q uses shell-style wildcards (* or ?). Users coming
// from Windows naturally type patterns like "Prix*".
func HasGlob(q string) bool { return strings.ContainsAny(q, "*?") }

// CompileGlob turns a shell-style glob (* and ?) into a case-insensitive,
// anchored regexp. Every other character matches literally.
func CompileGlob(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("(?i)^")
	for _, r := range glob {
		switch r {
		case '*':
			b.WriteString(".*")
		case '?':
			b.WriteString(".")
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// BuildSearchMatcher compiles a query in the given mode.
func BuildSearchMatcher(mode SearchMatchMode, query string) (EntryMatcher, error) {
	baseName := func(path string) string {
		if i := strings.LastIndex(path, "/"); i >= 0 {
			return path[i+1:]
		}
		return path
	}

	switch mode {
	case SearchModeRegex:
		re, err := regexp.Compile("(?i)" + query)
		if err != nil {
			return nil, fmt.Errorf("invalid regular expression: %v", err)
		}
		return func(path string) bool { return re.MatchString(baseName(path)) }, nil

	case SearchModePath:
		if HasGlob(query) {
			re, err := CompileGlob(query)
			if err != nil {
				return nil, fmt.Errorf("invalid search pattern: %v", err)
			}
			return func(path string) bool { return re.MatchString(path) }, nil
		}
		q := strings.ToLower(query)
		return func(path string) bool { return strings.Contains(strings.ToLower(path), q) }, nil

	case SearchModeName, "":
		if HasGlob(query) {
			re, err := CompileGlob(query)
			if err != nil {
				return nil, fmt.Errorf("invalid search pattern: %v", err)
			}
			return func(path string) bool { return re.MatchString(baseName(path)) }, nil
		}
		q := strings.ToLower(query)
		return func(path string) bool { return strings.Contains(strings.ToLower(baseName(path)), q) }, nil

	default:
		return nil, fmt.Errorf("unknown search mode: %q", string(mode))
	}
}

// OriginalFolderName is the last element of a backed-up folder's original
// path, whichever system took the backup: "/" and "\" both end an element.
// "" for a drive or share root ("C:\", "/") or no path, which are no folder
// name: the archive's own name is used then.
func OriginalFolderName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		p = p[i+1:]
	}
	if p == "" || p == "." || p == ".." || strings.HasSuffix(p, ":") {
		return ""
	}
	return p
}

// JoinOriginPath reconstructs the absolute on-disk location an archive entry
// came from, using the snapshot's meta sidecar. "" when no usable meta is
// available (legacy snapshot).
func JoinOriginPath(meta *BackupMeta, archivePath string) string {
	if meta == nil || meta.OriginalPath == "" {
		return ""
	}
	sep := "/"
	if meta.OS == "windows" || strings.Contains(meta.OriginalPath, "\\") {
		sep = "\\"
	}
	base := strings.TrimRight(meta.OriginalPath, sep)
	// The browse tree's paths start with the folder's own name, which
	// OriginalPath already ends with: kept, it showed C:\Data\Docs\Docs\file.txt.
	if name := OriginalFolderName(meta.OriginalPath); name != "" {
		if archivePath == name {
			archivePath = ""
		} else {
			archivePath = strings.TrimPrefix(archivePath, name+"/")
		}
	}
	if archivePath == "" {
		return base
	}
	return base + sep + strings.ReplaceAll(archivePath, "/", sep)
}

// FormatSearchBound renders a date bound for a log line; "∞" marks an open end.
func FormatSearchBound(t time.Time) string {
	if t.IsZero() {
		return "∞"
	}
	return t.Format("2006-01-02")
}

// RunFileSearch scans the snapshots of src within the period for entries
// matching the query. Results are newest snapshot first.
func RunFileSearch(p SearchParams, src SearchSource) (*SearchResult, error) {
	if strings.TrimSpace(p.Query) == "" {
		return nil, fmt.Errorf("search term required")
	}
	matcher, err := BuildSearchMatcher(p.Mode, p.Query)
	if err != nil {
		return nil, err
	}
	logf := func(format string, a ...interface{}) {
		if p.Log != nil {
			p.Log(fmt.Sprintf(format, a...))
		}
	}
	cancelled := func() bool { return p.Cancelled != nil && p.Cancelled() }

	snaps, err := src.Snapshots(p.HostPrefix)
	if err != nil {
		return nil, fmt.Errorf("listing the snapshots: %v", err)
	}
	targets := make([]SearchSnapshot, 0, len(snaps))
	for _, s := range snaps {
		if !p.From.IsZero() && s.Time.Before(p.From) {
			continue
		}
		if !p.To.IsZero() && s.Time.After(p.To) {
			continue
		}
		targets = append(targets, s)
	}
	// Newest first so the most likely-relevant matches surface first.
	sort.SliceStable(targets, func(i, j int) bool { return targets[i].Time.After(targets[j].Time) })

	logf("Search: prefix=%q query=%q mode=%s period=[%s..%s] assembleMissing=%v -> %d snapshot(s) in range",
		p.HostPrefix, p.Query, p.Mode, FormatSearchBound(p.From), FormatSearchBound(p.To), p.AssembleMissing, len(targets))

	result := &SearchResult{Hits: make([]SearchHit, 0, 64), SnapshotsInRange: len(targets)}
	denom := len(targets)
	if denom == 0 {
		denom = 1
	}

	for i, tg := range targets {
		if cancelled() {
			result.Cancelled = true
			logf("Search: cancelled by user")
			break
		}
		if p.OnProgress != nil {
			p.OnProgress(float64(i)/float64(denom),
				fmt.Sprintf("Searching %s (%s), %d/%d", tg.BackupID, tg.Time.Format("2006-01-02 15:04"), i+1, len(targets)))
		}

		var tree *SearchTree
		fromCache := false
		if cached, ok := src.Cached(tg); ok && cached != nil {
			tree = cached
			fromCache = true
			result.SnapshotsSearched++
		} else if p.AssembleMissing {
			t, aerr := src.Assemble(tg)
			if aerr != nil {
				// Cancelling aborts the in-flight assembly mid-snapshot: a user
				// cancel, not a failed snapshot to skip past.
				if errors.Is(aerr, ErrReadCancelled) || cancelled() {
					result.Cancelled = true
					logf("Search: cancelled by user during snapshot assembly")
					break
				}
				if p.Fatal != nil && p.Fatal(aerr) {
					return nil, aerr
				}
				logf("Search: assemble %s@%d failed: %v", tg.BackupID, tg.Time.Unix(), aerr)
				result.SnapshotsSkipped++
				continue
			}
			tree = t
			result.SnapshotsSearched++
			result.SnapshotsAssembled++
		} else {
			result.SnapshotsSkipped++
			continue
		}

		for _, e := range tree.Entries {
			if !matcher(e.Path) {
				continue
			}
			result.Hits = append(result.Hits, SearchHit{
				BackupType:   tg.BackupType,
				BackupID:     tg.BackupID,
				SnapshotTime: tg.Time.Unix(),
				Path:         e.Path,
				OriginPath:   JoinOriginPath(tree.Meta, e.Path),
				IsDir:        e.IsDir,
				Size:         e.Size,
				ModTime:      e.ModTime,
				FromCache:    fromCache,
			})
			if len(result.Hits) >= MaxSearchHits {
				result.Truncated = true
				break
			}
		}
		if result.Truncated {
			logf("Search: hit cap of %d results, stopping", MaxSearchHits)
			break
		}
	}

	if p.OnProgress != nil {
		p.OnProgress(1.0, fmt.Sprintf("Done: %d result(s)", len(result.Hits)))
	}
	logf("Search done: %d hits, %d searched, %d assembled, %d skipped, truncated=%v cancelled=%v",
		len(result.Hits), result.SnapshotsSearched, result.SnapshotsAssembled, result.SnapshotsSkipped, result.Truncated, result.Cancelled)
	return result, nil
}
