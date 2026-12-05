package pbscommon

import (
	"fmt"
	"os/user"
	"sort"
	"strconv"
	"strings"
)

// OwnerMap changes the owners a restore gives the files it puts back, for a
// restore onto a computer where the people are the same but their numbers
// are not: richard is uid 1000 on his laptop and 1512 on his desktop. The
// official client has no such option; it always applies the recorded owners.
//
// AllUID or AllGID, when set, give every entry that owner or group; otherwise
// UID and GID map single recorded numbers to others, and every number not
// listed stays as recorded. A map only changes anything where a restore puts
// owners back at all: run as root, with owners restored. A restore not run as
// root makes every file the restoring account's anyway.
type OwnerMap struct {
	UID    map[uint32]uint32
	GID    map[uint32]uint32
	AllUID *uint32
	AllGID *uint32
}

// IsZero reports whether the map changes nothing.
func (m *OwnerMap) IsZero() bool {
	return m == nil || (len(m.UID) == 0 && len(m.GID) == 0 && m.AllUID == nil && m.AllGID == nil)
}

// Apply returns the owner and group a restored entry recorded as uid:gid
// gets. A nil map returns them as they are.
func (m *OwnerMap) Apply(uid, gid uint32) (uint32, uint32) {
	if m == nil {
		return uid, gid
	}
	if m.AllUID != nil {
		uid = *m.AllUID
	} else if v, ok := m.UID[uid]; ok {
		uid = v
	}
	if m.AllGID != nil {
		gid = *m.AllGID
	} else if v, ok := m.GID[gid]; ok {
		gid = v
	}
	return uid, gid
}

// String describes the map for a log line.
func (m *OwnerMap) String() string {
	if m.IsZero() {
		return "owners as recorded"
	}
	var parts []string
	if m.AllUID != nil {
		parts = append(parts, fmt.Sprintf("every file owned by uid %d", *m.AllUID))
	}
	if m.AllGID != nil {
		parts = append(parts, fmt.Sprintf("every file in group %d", *m.AllGID))
	}
	pairs := func(kind string, mm map[uint32]uint32) {
		keys := make([]uint32, 0, len(mm))
		for k := range mm {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %d as %d", kind, k, mm[k]))
		}
	}
	if m.AllUID == nil {
		pairs("uid", m.UID)
	}
	if m.AllGID == nil {
		pairs("gid", m.GID)
	}
	return strings.Join(parts, ", ")
}

// lookupID turns a user or group name, or a number, into its number on this
// computer.
func lookupID(s string, group bool) (uint32, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty name")
	}
	if n, err := strconv.ParseUint(s, 10, 32); err == nil {
		return uint32(n), nil
	}
	var id string
	if group {
		g, err := user.LookupGroup(s)
		if err != nil {
			return 0, fmt.Errorf("no group %q on this computer", s)
		}
		id = g.Gid
	} else {
		u, err := user.Lookup(s)
		if err != nil {
			return 0, fmt.Errorf("no user %q on this computer", s)
		}
		id = u.Uid
	}
	n, err := strconv.ParseUint(id, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%q has no numeric id here (%s)", s, id)
	}
	return uint32(n), nil
}

// ParseOwnerMap builds a map from the restore options:
//
//   - owner, "user", "user:group" or ":group" (names on this computer or
//     numbers): every restored entry gets that owner and/or group;
//   - mapUID and mapGID, each "FROM:TO" (FROM the number in the backup, TO a
//     number or a name on this computer), possibly several separated by
//     commas: those numbers change, the rest stay.
//
// owner wins over a map of the same kind. All empty gives nil.
func ParseOwnerMap(owner string, mapUID, mapGID []string) (*OwnerMap, error) {
	m := &OwnerMap{}
	if owner = strings.TrimSpace(owner); owner != "" {
		u, g, hasGroup := strings.Cut(owner, ":")
		if u != "" {
			id, err := lookupID(u, false)
			if err != nil {
				return nil, fmt.Errorf("owner: %w", err)
			}
			m.AllUID = &id
		}
		if hasGroup && g != "" {
			id, err := lookupID(g, true)
			if err != nil {
				return nil, fmt.Errorf("owner group: %w", err)
			}
			m.AllGID = &id
		}
		if m.AllUID == nil && m.AllGID == nil {
			return nil, fmt.Errorf("owner %q names no user or group", owner)
		}
	}
	parse := func(list []string, group bool) (map[uint32]uint32, error) {
		out := map[uint32]uint32{}
		for _, item := range list {
			for _, pair := range strings.Split(item, ",") {
				pair = strings.TrimSpace(pair)
				if pair == "" {
					continue
				}
				from, to, ok := strings.Cut(pair, ":")
				if !ok {
					return nil, fmt.Errorf("%q is not FROM:TO", pair)
				}
				f, err := strconv.ParseUint(strings.TrimSpace(from), 10, 32)
				if err != nil {
					return nil, fmt.Errorf("%q: the number in the backup must be a number", pair)
				}
				t, err := lookupID(to, group)
				if err != nil {
					return nil, fmt.Errorf("%q: %w", pair, err)
				}
				out[uint32(f)] = t
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	var err error
	if m.UID, err = parse(mapUID, false); err != nil {
		return nil, fmt.Errorf("uid map: %w", err)
	}
	if m.GID, err = parse(mapGID, true); err != nil {
		return nil, fmt.Errorf("gid map: %w", err)
	}
	if m.IsZero() {
		return nil, nil
	}
	return m, nil
}
