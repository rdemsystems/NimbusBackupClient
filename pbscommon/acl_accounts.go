package pbscommon

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ACLAccountCheck says whether a backup's ACLs suit this computer: whether
// the accounts they name exist here. Restoring ACLs that name accounts this
// computer does not have can leave files that only an administrator can
// open, so the app and the text window start with Restore ACLs unticked when
// Different is true and ask; the command line restores them and warns.
type ACLAccountCheck struct {
	// Different: the backup comes from another system whose accounts this
	// one does not have.
	Different bool `json:"different"`
	// Unknown lists up to maxUnknownShown accounts (SIDs on Windows) named
	// in the backup's ACLs that do not exist here; UnknownCount counts all.
	Unknown      []string `json:"unknown,omitempty"`
	UnknownCount int      `json:"unknown_count"`
	// Reason is one plain sentence for the user, empty when not Different.
	Reason string `json:"reason,omitempty"`
}

const maxUnknownShown = 5

// accountSID matches the SIDs of real accounts and groups in an SDDL: local
// and domain ones (S-1-5-21-...) and Microsoft Entra ones (S-1-12-1-...).
// Built-in ones (SYSTEM, Administrators, Users, Everyone, CREATOR OWNER and
// the like) exist on every Windows and are written as short codes or other
// SIDs, so they never count.
var accountSID = regexp.MustCompile(`S-1-(?:5-21|12-1)(?:-\d+)+`)

// sddlAccounts returns the distinct account SIDs named in the SDDLs.
func sddlAccounts(sddls []string) []string {
	seen := map[string]bool{}
	for _, s := range sddls {
		for _, sid := range accountSID.FindAllString(s, -1) {
			seen[strings.ToUpper(sid)] = true
		}
	}
	out := make([]string, 0, len(seen))
	for sid := range seen {
		out = append(out, sid)
	}
	sort.Strings(out)
	return out
}

// CheckACLAccounts looks at a snapshot's details file. On Windows it asks
// Windows about every account its permissions name, which is what matters:
// a rebuilt computer with the same name has new accounts, while another
// computer in the same domain knows the domain's. Elsewhere, where ACLs name
// user and group numbers that exist on most systems, it compares the
// backed-up computer's machine id with this one's, or its name when the
// backup is older than 2.1. A backup with no details file (the official
// client's, or one with no ACLs) is taken as the same system.
func CheckACLAccounts(meta *CombinedBackupFileMeta) ACLAccountCheck {
	if meta == nil {
		return ACLAccountCheck{}
	}
	var sddls []string
	for _, a := range meta.Archives {
		if a != nil {
			sddls = append(sddls, a.SDDLs...)
		}
	}
	if len(sddls) > 0 {
		return checkSIDs(sddlAccounts(sddls), lookupSID)
	}
	return checkMachine(meta.MachineID, meta.Host, MachineID(), localHostname())
}

// checkSIDs counts the SIDs that known says do not exist here.
func checkSIDs(sids []string, known func(string) bool) ACLAccountCheck {
	var c ACLAccountCheck
	if known == nil {
		return c // not on Windows: SIDs mean nothing here
	}
	for _, sid := range sids {
		if known(sid) {
			continue
		}
		c.UnknownCount++
		if len(c.Unknown) < maxUnknownShown {
			c.Unknown = append(c.Unknown, sid)
		}
	}
	if c.UnknownCount > 0 {
		c.Different = true
		c.Reason = pluralAccounts(c.UnknownCount) + " named in these files' permissions do not exist on this computer. Restored, those files may open only for an administrator."
	}
	return c
}

func pluralAccounts(n int) string {
	if n == 1 {
		return "1 account"
	}
	return strconv.Itoa(n) + " accounts"
}

// checkMachine compares the backed-up computer with this one.
func checkMachine(backupID, backupHost, localID, localHost string) ACLAccountCheck {
	var c ACLAccountCheck
	switch {
	case backupID != "" && localID != "":
		c.Different = backupID != localID
	case backupHost != "" && localHost != "":
		c.Different = !strings.EqualFold(shortHost(backupHost), shortHost(localHost))
	}
	if c.Different {
		c.Reason = "These files were backed up on another computer (" + backupHost + "). Its users and groups may not be the ones here, so restored ACLs may give the wrong people access."
	}
	return c
}

func shortHost(h string) string {
	h = strings.TrimSpace(h)
	if i := strings.IndexByte(h, '.'); i > 0 {
		h = h[:i]
	}
	return h
}

func localHostname() string {
	h, _ := os.Hostname()
	return h
}
