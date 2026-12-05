package main

import (
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"pbscommon"
)

// The search logic (match modes, wildcards, the period, the result cap, the
// loop over the snapshots) lives in pbscommon/filesearch.go, shared with the
// text window. This file is the app's side: where the file lists come from
// (the local listing cache, then assembling) and the names the frontend and
// the tests already use.

// maxSearchHits caps how many matches we collect before stopping.
const maxSearchHits = pbscommon.MaxSearchHits

// searchCancelled is flipped by CancelFileSearch to abort an in-flight search
// between snapshots. A single global is enough: the GUI only runs one search
// at a time.
var searchCancelled atomic.Bool

// SearchMatchMode selects how Query is interpreted.
type SearchMatchMode = pbscommon.SearchMatchMode

const (
	SearchModeName  = pbscommon.SearchModeName
	SearchModeRegex = pbscommon.SearchModeRegex
	SearchModePath  = pbscommon.SearchModePath
)

// SearchHit is a single matching entry found in a snapshot.
type SearchHit = pbscommon.SearchHit

// SearchResult bundles the matches with a summary of what was (and wasn't)
// scanned, so the UI can warn when results may be incomplete.
type SearchResult = pbscommon.SearchResult

// SearchOptions parameterizes a cross-snapshot file search.
//
// HostPrefix filters which backups are scanned: every backup-id containing the
// prefix is included, so all split parts of a host (HOST_PART-A, HOST_D_DATA…)
// are searched together, so the user doesn't have to know which part holds the
// file. From/To bound the snapshot period (inclusive); a zero time means
// unbounded on that side.
//
// AssembleMissing controls cost: when false only snapshots already in the local
// listing cache are searched (instant, no download). When true, snapshots not
// in cache are downloaded + assembled (slow, needs temp space) and cached for
// next time.
type SearchOptions struct {
	BaseURL         string
	AuthID          string
	Secret          string
	Ticket          string
	CSRFToken       string
	Datastore       string
	Namespace       string
	CertFingerprint string

	HostPrefix      string
	Query           string
	Mode            SearchMatchMode
	From            time.Time
	To              time.Time
	AssembleMissing bool

	// Crypt unlocks encrypted snapshots, carried into every per-snapshot
	// RestoreOptions so the archive walk can decrypt and verify chunks.
	Crypt *pbscommon.CryptConfig

	OnProgress func(percent float64, message string)
}

// CancelFileSearch requests the running search to stop at the next snapshot
// boundary. Safe to call when no search is running.
func CancelFileSearch() { searchCancelled.Store(true) }

// entryMatcher reports whether an archive entry matches the query.
type entryMatcher = pbscommon.EntryMatcher

func hasGlob(q string) bool { return pbscommon.HasGlob(q) }

func compileGlob(glob string) (*regexp.Regexp, error) { return pbscommon.CompileGlob(glob) }

func buildMatcher(mode SearchMatchMode, query string) (entryMatcher, error) {
	return pbscommon.BuildSearchMatcher(mode, query)
}

// joinOriginPath reconstructs the absolute on-disk location an archive entry
// came from, using the snapshot's meta sidecar. Returns "" when no usable meta
// is available (legacy snapshot).
func joinOriginPath(meta *BackupMeta, archivePath string) string {
	return pbscommon.JoinOriginPath(meta, archivePath)
}

// fmtTime renders a bound for logging; "∞" marks an open end.
func fmtTime(t time.Time) string { return pbscommon.FormatSearchBound(t) }

// appSearchSource gives the shared search the app's snapshots: the listing
// cache first, assembling (download and read) for the ones not cached.
type appSearchSource struct {
	opts SearchOptions
}

func (s appSearchSource) restoreOptions(sn pbscommon.SearchSnapshot) RestoreOptions {
	return RestoreOptions{
		BaseURL:         s.opts.BaseURL,
		AuthID:          s.opts.AuthID,
		Secret:          s.opts.Secret,
		Ticket:          s.opts.Ticket,
		CSRFToken:       s.opts.CSRFToken,
		Datastore:       s.opts.Datastore,
		Namespace:       s.opts.Namespace,
		CertFingerprint: s.opts.CertFingerprint,
		BackupID:        sn.BackupID,
		SnapshotTime:    sn.Time,
		Crypt:           s.opts.Crypt,
	}
}

func (s appSearchSource) Snapshots(hostPrefix string) ([]pbscommon.SearchSnapshot, error) {
	o := s.opts
	snaps, err := ListSnapshotsInline(o.BaseURL, o.AuthID, o.Secret, o.Ticket, o.CSRFToken,
		o.Datastore, o.Namespace, o.CertFingerprint, hostPrefix)
	if err != nil {
		return nil, err
	}
	out := make([]pbscommon.SearchSnapshot, 0, len(snaps))
	for _, sn := range snaps {
		out = append(out, pbscommon.SearchSnapshot{BackupType: sn.BackupType, BackupID: sn.BackupID, Time: sn.BackupTime})
	}
	return out, nil
}

func toSearchEntries(es []SnapshotEntry) []pbscommon.SearchEntry {
	out := make([]pbscommon.SearchEntry, len(es))
	for i, e := range es {
		out[i] = pbscommon.SearchEntry(e)
	}
	return out
}

func (s appSearchSource) Cached(sn pbscommon.SearchSnapshot) (*pbscommon.SearchTree, bool) {
	cached, ok := loadSnapshotTreeCache(buildSnapshotCacheKey(s.restoreOptions(sn)))
	if !ok {
		return nil, false
	}
	return &pbscommon.SearchTree{Entries: toSearchEntries(cached.Entries), Meta: cached.Meta}, true
}

func (s appSearchSource) Assemble(sn pbscommon.SearchSnapshot) (*pbscommon.SearchTree, error) {
	ropts := s.restoreOptions(sn)
	es, meta, err := assembleSnapshotTree(ropts, "backup.pxar.didx", "Search", searchCancelled.Load)
	if err != nil {
		return nil, err
	}
	// Don't persist a partially-read snapshot if a cancel landed during the
	// cheap meta read (meta may be nil): let the next search re-assemble.
	if !searchCancelled.Load() {
		if serr := saveSnapshotTreeCache(buildSnapshotCacheKey(ropts), es, meta); serr != nil {
			writeBackupLog(fmt.Sprintf("Search: cache write failed for %s: %v", sn.BackupID, serr))
		}
	}
	return &pbscommon.SearchTree{Entries: toSearchEntries(es), Meta: meta}, nil
}

// SearchFilesInline scans the snapshots of every backup-id matching HostPrefix
// within the requested period and returns entries matching Query. Cached
// listings are searched for free; uncached snapshots are assembled only when
// AssembleMissing is set. Results are newest-snapshot-first.
func SearchFilesInline(opts SearchOptions) (*SearchResult, error) {
	if opts.BaseURL == "" || ((opts.AuthID == "" || opts.Secret == "") && opts.Ticket == "") {
		return nil, fmt.Errorf("PBS connection parameters required")
	}
	if opts.Datastore == "" {
		return nil, fmt.Errorf("datastore required")
	}
	if strings.TrimSpace(opts.Query) == "" {
		return nil, fmt.Errorf("search term required")
	}
	if _, err := buildMatcher(opts.Mode, opts.Query); err != nil {
		return nil, err
	}

	searchCancelled.Store(false)

	return pbscommon.RunFileSearch(pbscommon.SearchParams{
		HostPrefix:      opts.HostPrefix,
		Query:           opts.Query,
		Mode:            opts.Mode,
		From:            opts.From,
		To:              opts.To,
		AssembleMissing: opts.AssembleMissing,
		OnProgress:      opts.OnProgress,
		Cancelled:       searchCancelled.Load,
		Log:             writeBackupLog,
	}, appSearchSource{opts: opts})
}
