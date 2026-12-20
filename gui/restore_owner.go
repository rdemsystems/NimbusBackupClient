package main

import (
	"fmt"
	"strings"
	"sync"

	"pbscommon"
)

// Owner mapping for the app's restore (GAP-1 of the restore matrix): restore
// as a chosen owner, or with some recorded uids and gids changed. The restore
// screen sends its fields inside the RestoreRequest (Owners), so they belong
// to that one restore. The older way, SetRestoreOwnerMap just before the
// restore, is kept for the app; the web page never uses it, as one value for
// the whole service could be taken by another person's restore. Not in the
// official client.

var pendingOwnerMap struct {
	sync.Mutex
	m *pbscommon.OwnerMap
}

// RestoreOwnerMapAvailable reports whether owner mapping does anything here:
// only a restore run as root on Unix puts owners back.
func (a *App) RestoreOwnerMapAvailable() bool { return restoreOwnershipEnabled() }

// parseRestoreOwners checks the owner fields; nil when all are empty.
func parseRestoreOwners(o RestoreOwners) (*pbscommon.OwnerMap, error) {
	list := func(s string) []string {
		if s = strings.TrimSpace(s); s != "" {
			return []string{s}
		}
		return nil
	}
	m, err := pbscommon.ParseOwnerMap(o.Owner, list(o.MapUIDs), list(o.MapGIDs))
	if err != nil {
		return nil, fmt.Errorf("owners: %w", err)
	}
	return m, nil
}

// SetRestoreOwnerMap checks the restore screen's owner fields and keeps them
// for the next restore that does not carry its own (RestoreRequest.Owners).
func (a *App) SetRestoreOwnerMap(owner, mapUIDs, mapGIDs string) error {
	m, err := parseRestoreOwners(RestoreOwners{Owner: owner, MapUIDs: mapUIDs, MapGIDs: mapGIDs})
	if err != nil {
		return err
	}
	pendingOwnerMap.Lock()
	pendingOwnerMap.m = m
	pendingOwnerMap.Unlock()
	return nil
}

// takeRestoreOwnerMap returns the map set for this restore and clears it, so
// a later restore (Undelete, Roll back, the next one) does not reuse it.
func takeRestoreOwnerMap() *pbscommon.OwnerMap {
	pendingOwnerMap.Lock()
	defer pendingOwnerMap.Unlock()
	m := pendingOwnerMap.m
	pendingOwnerMap.m = nil
	return m
}

// restoreOwnerSource is where a restore's owner map comes from: its own
// (own true, map possibly nil for "as recorded") or the pending one.
type restoreOwnerSource struct {
	own bool
	m   *pbscommon.OwnerMap
}

// ownerMap is the map the restore uses.
func (s restoreOwnerSource) ownerMap() *pbscommon.OwnerMap {
	if s.own {
		return s.m
	}
	return takeRestoreOwnerMap()
}
