package main

import (
	"sort"
	"strings"
)

// mountPlace is a mounted file system offered as a place: where it is, and
// whether it is a network share (and what is mounted there).
type mountPlace struct {
	At      string
	Network bool
	Source  string
}

// mappedDrive is a drive letter a user mapped to a share.
type mappedDrive struct {
	Letter string // "Z"
	Remote string // \\server\share
}

// How an account's mapped drives are read (Windows; tests stand in): from
// its own registry hive's Network key (HKEY_USERS\<SID>\Network, only while
// the hive is loaded, that is while the account is signed in on the
// computer; it is never loaded for this). The SID is the one of the web
// sign-in's logon token, never found from a name, which with a directory
// sign-in could be another person's.
var (
	readNetworkDrives  = userNetworkDrives
	maxMappedDriveRead = 26
)

// accountMappedDrives is the mapped drives of the account with sid, by
// letter. Nothing without a SID, when its hive is not loaded, or on other
// systems.
func accountMappedDrives(sid string) []mappedDrive {
	return mappedDrivesFor(sid, readNetworkDrives)
}

// mappedDrivesFor is accountMappedDrives with its look-up given.
func mappedDrivesFor(sid string, read func(string) (map[string]string, error)) []mappedDrive {
	if !validUserSID(sid) {
		return nil
	}
	drives, err := read(sid)
	if err != nil {
		return nil
	}
	var out []mappedDrive
	for letter, remote := range drives {
		l := strings.ToUpper(strings.TrimSpace(letter))
		if len(l) != 1 || l[0] < 'A' || l[0] > 'Z' {
			continue
		}
		remote = strings.TrimRight(strings.TrimSpace(remote), `\`)
		if _, _, ok := splitShare(remote); !ok || strings.HasPrefix(remote, `\\?\`) || strings.HasPrefix(remote, `\\.\`) {
			continue
		}
		out = append(out, mappedDrive{Letter: l, Remote: remote})
		if len(out) >= maxMappedDriveRead {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Letter < out[j].Letter })
	return out
}

// validUserSID accepts a SID's text form (S-1-5-21-...) and nothing that
// could reach another key of HKEY_USERS.
func validUserSID(sid string) bool {
	if !strings.HasPrefix(sid, "S-1-") || len(sid) > 200 {
		return false
	}
	for _, r := range sid[4:] {
		if (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// withoutMappedDriveRoots leaves out the roots that are a mapped drive read
// from the program's own registry (listRoots on Windows: a share's path):
// for the service that is its own account's, never the web page's user's.
func withoutMappedDriveRoots(roots []DirEntry) []DirEntry {
	out := roots[:0:0]
	for _, r := range roots {
		if strings.HasPrefix(r.Path, `\\`) {
			continue
		}
		out = append(out, r)
	}
	return out
}
