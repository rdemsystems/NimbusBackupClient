package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"pbscommon"
)

// Searching for a file across the snapshots of a server, as the desktop app's
// Restore search does. The search itself is the shared one in pbscommon
// (filesearch.go: match modes, wildcards, period, result cap); this file gives
// it the window's snapshots and file lists.

// SearchRequest is one search of the Search screen.
type SearchRequest struct {
	HostPrefix      string // backup names containing it are searched; "" is all
	Query           string
	Mode            pbscommon.SearchMatchMode
	From, To        time.Time // the period, inclusive; zero is open
	AssembleMissing bool      // also read snapshots that have no file list (slow)
	Passphrase      string    // of the server's key, when it needs one
}

// searchBackend is the search, an extra interface beside Backend as
// restoreWithBackend is: the screen type-asserts it.
type searchBackend interface {
	// SearchFiles searches the snapshots of a server. progress is called as it
	// goes, cancelled is asked between snapshots. ErrNeedPassphrase (or an
	// error saying the key "could not be unlocked") means an encrypted snapshot
	// needs the passphrase of the key.
	SearchFiles(serverID string, req SearchRequest, progress func(percent float64, message string), cancelled func() bool) (*pbscommon.SearchResult, error)
}

// catalogSearchSource is the shared search's source for the window: a
// snapshot's catalog is its cheap file list; one without a catalog is walked
// only when the search asks for it.
type catalogSearchSource struct {
	list    func() ([]SnapshotInfo, error)
	catalog func(SnapshotInfo) ([]CatalogItem, error)
	walk    func(SnapshotInfo) ([]CatalogItem, error)

	infos   map[string]SnapshotInfo
	passErr error // the key needs its passphrase (or the one given is wrong)
}

func searchKey(id string, t time.Time) string { return fmt.Sprintf("%s@%d", id, t.Unix()) }

func (c *catalogSearchSource) Snapshots(prefix string) ([]pbscommon.SearchSnapshot, error) {
	infos, err := c.list()
	if err != nil {
		return nil, err
	}
	c.infos = map[string]SnapshotInfo{}
	var out []pbscommon.SearchSnapshot
	for _, s := range infos {
		if prefix != "" && !strings.Contains(s.BackupID, prefix) {
			continue
		}
		c.infos[searchKey(s.BackupID, s.Time)] = s
		out = append(out, pbscommon.SearchSnapshot{BackupType: s.Type, BackupID: s.BackupID, Time: s.Time})
	}
	return out, nil
}

func isPassphraseErr(err error) bool {
	return errors.Is(err, ErrNeedPassphrase) || (err != nil && strings.Contains(err.Error(), "could not be unlocked"))
}

func toTree(items []CatalogItem) *pbscommon.SearchTree {
	t := &pbscommon.SearchTree{Entries: make([]pbscommon.SearchEntry, 0, len(items))}
	for _, it := range items {
		e := pbscommon.SearchEntry{Path: it.Path, IsDir: it.Dir, Size: it.Size}
		if !it.Mod.IsZero() {
			e.ModTime = it.Mod.Unix()
		}
		t.Entries = append(t.Entries, e)
	}
	return t
}

func (c *catalogSearchSource) Cached(sn pbscommon.SearchSnapshot) (*pbscommon.SearchTree, bool) {
	s := c.infos[searchKey(sn.BackupID, sn.Time)]
	if !s.HasCatalog || len(s.Archives) == 0 || c.passErr != nil {
		return nil, false
	}
	items, err := c.catalog(s)
	if err != nil {
		if isPassphraseErr(err) {
			c.passErr = err
		}
		return nil, false
	}
	return toTree(items), true
}

func (c *catalogSearchSource) Assemble(sn pbscommon.SearchSnapshot) (*pbscommon.SearchTree, error) {
	s := c.infos[searchKey(sn.BackupID, sn.Time)]
	if len(s.Archives) == 0 {
		return nil, fmt.Errorf("a disk image holds no files to search")
	}
	if c.walk == nil {
		return nil, fmt.Errorf("this snapshot cannot be read here")
	}
	if c.passErr != nil {
		return nil, c.passErr
	}
	items, err := c.walk(s)
	if err != nil {
		if isPassphraseErr(err) {
			c.passErr = err
		}
		return nil, err
	}
	return toTree(items), nil
}

// run is the shared search over this source. A key that needs its passphrase
// ends it with that error so the screen can ask for it.
func (c *catalogSearchSource) run(req SearchRequest, progress func(float64, string), cancelled func() bool) (*pbscommon.SearchResult, error) {
	res, err := pbscommon.RunFileSearch(pbscommon.SearchParams{
		HostPrefix:      req.HostPrefix,
		Query:           req.Query,
		Mode:            req.Mode,
		From:            req.From,
		To:              req.To,
		AssembleMissing: req.AssembleMissing,
		OnProgress:      progress,
		Cancelled:       func() bool { return c.passErr != nil || (cancelled != nil && cancelled()) },
		Fatal:           isPassphraseErr,
	}, c)
	if c.passErr != nil {
		return nil, c.passErr
	}
	return res, err
}

// walkSnapshot lists the files of a snapshot that has no catalog by reading
// its data archives, with the archive's name first in each path as a catalog
// does.
func walkSnapshot(a Access, s SnapshotInfo, passphrase string) ([]CatalogItem, error) {
	c, err := a.clientFor(s, passphrase)
	if err != nil {
		return nil, err
	}
	c.Connect(true, s.Type)
	defer c.Close()
	var out []CatalogItem
	for _, arch := range s.Archives {
		reader, err := openArchiveReader(c, arch)
		if err != nil {
			return nil, err
		}
		es, err := reader.ListEntries()
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", arch, err)
		}
		out = append(out, CatalogItem{Path: arch, Dir: true})
		for _, e := range es {
			item := CatalogItem{Path: arch + "/" + e.Path, Dir: e.IsDir, Size: e.Size}
			if e.ModTime > 0 {
				item.Mod = time.Unix(e.ModTime, 0)
			}
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (b *serviceBackend) SearchFiles(serverID string, req SearchRequest, progress func(float64, string), cancelled func() bool) (*pbscommon.SearchResult, error) {
	acc, err := b.access(serverID)
	if err != nil {
		return nil, err
	}
	src := &catalogSearchSource{
		list: func() ([]SnapshotInfo, error) {
			manifests, err := acc.client("host", "", time.Now()).ListSnapshots()
			if err != nil {
				return nil, err
			}
			out := make([]SnapshotInfo, 0, len(manifests))
			for _, m := range manifests {
				out = append(out, manifestToInfo(m))
			}
			return out, nil
		},
		catalog: func(s SnapshotInfo) ([]CatalogItem, error) { return readCatalog(acc, s, req.Passphrase) },
		walk:    func(s SnapshotInfo) ([]CatalogItem, error) { return walkSnapshot(acc, s, req.Passphrase) },
	}
	return src.run(req, progress, cancelled)
}

// The demo computer's search: the made-up backups' catalogs. The photos backup
// is encrypted, so the passphrase prompt can be tried.
func (d *demoBackend) SearchFiles(serverID string, req SearchRequest, progress func(float64, string), cancelled func() bool) (*pbscommon.SearchResult, error) {
	src := &catalogSearchSource{
		list: func() ([]SnapshotInfo, error) {
			groups, _ := d.RestoreGroups(serverID)
			var out []SnapshotInfo
			for _, g := range groups {
				snaps, _ := d.RestoreSnapshots(serverID, g)
				out = append(out, snaps...)
			}
			return out, nil
		},
		catalog: func(s SnapshotInfo) ([]CatalogItem, error) { return d.RestoreCatalog(serverID, s, req.Passphrase) },
	}
	return src.run(req, progress, cancelled)
}
