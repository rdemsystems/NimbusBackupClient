package main

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
)

// debugInfoText is the debug-info.txt of a logs bundle: the system header,
// debug logging's state, and with withSettings the settings and Backup Sets
// with every secret, e-mail address, user name and command left out (only
// whether one is set). The service gives the settings only to a program that
// holds its token: its logs bundle is given to any user of the computer.
func (a *App) debugInfoText(withSettings bool) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	line("Debug information, saved %s", time.Now().Format("2006-01-02 15:04:05 MST"))
	line("")
	var sources []string
	var jobs []ScheduledJob
	if withSettings {
		if j, err := a.GetScheduledJobs(); err == nil {
			jobs = j
		}
		seen := map[string]bool{}
		for _, j := range jobs {
			for _, d := range j.BackupDirs {
				if !seen[d] {
					seen[d] = true
					sources = append(sources, d)
				}
			}
		}
	}
	for _, l := range debugHeaderLines(sources) {
		line("%s", l)
	}
	if !withSettings {
		line("")
		line("Settings and Backup Sets: not included (the logs were asked for without the service's token).")
		return b.String()
	}
	c := a.config
	if c == nil {
		c = &Config{}
	}
	set := func(v string) string {
		if v == "" {
			return "not set"
		}
		return "set"
	}
	line("")
	line("Settings (secrets, addresses and user names left out):")
	line("  max concurrent runs: %d", clampRunLimit(c.MaxConcurrentRuns))
	line("  speed limits MB/s: upload %d, download %d, disk read %d", c.UploadLimitMBps, c.DownloadLimitMBps, c.DiskReadLimitMBps)
	line("  upload threads: %d (0 auto), chunk timeout: %d s (0 default)", c.UploadThreads, c.ChunkTimeoutSeconds)
	line("  compression: %s", compressionSetting(c))
	line("  run logs kept: %d weeks (0 all)", logRetentionSetting(c))
	line("  VSS: %v, parallel restore: %v, read-ahead: %v (%d workers)", c.UseVSS, c.ParallelRestore, c.ParallelBackupRead, c.BackupReadWorkers)
	line("  e-mail account: server %s, user %s, password %s, from %s", set(c.SMTPHost), set(c.SMTPUsername), set(c.SMTPPassword), set(c.EmailFrom))
	line("  network share logins: %d", len(c.ShareLogins))
	line("  default server: %q", c.DefaultPBSID)
	servers := c.serversSnapshot()
	ids := make([]string, 0, len(servers))
	for id := range servers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := servers[id]
		auth := "API token"
		if s.AuthID == "" && s.Username != "" {
			auth = "user name and password"
		}
		key := "none"
		if s.EncryptionKeyFile != "" {
			key = "set (" + firstNonEmptyString(s.CryptMode, "encrypt") + ")"
		}
		line("  server %q: %s, datastore %q, namespace %q, sign-in %s, fingerprint pinned %v, key %s",
			id, serverAddress(s.BaseURL), s.Datastore, s.Namespace, auth, s.CertFingerprint != "", key)
	}
	line("")
	line("Backup Sets (%d; commands and e-mail addresses left out):", len(jobs))
	for _, j := range jobs {
		line("  %q (id %s): type %s, enabled %v, schedule %s (%d schedules), next run %q, last run %q",
			j.Name, j.ID, firstNonEmptyString(j.BackupType, "folders"), j.Enabled, firstNonEmptyString(j.ScheduleMode, j.TriggerMode), len(j.Schedules), j.NextRun, j.LastRun)
		line("    server %q, backup id %q, sources %q, disks %d, %d exclusion patterns, VSS %v, snapshots off %v, change detection %q",
			j.PBSServerID, j.BackupID, j.BackupDirs, len(j.DriveLetters), len(j.ExcludeList), j.UseVSS, j.SnapshotsOff, j.ChangeDetectionMode)
		line("    on battery %q, e-mail on success %v, on failure %v, program before %s, after %s",
			j.OnBattery, j.EmailOnSuccess, j.EmailOnFailure, set(j.RunAppBefore), set(j.RunAppAfter))
	}
	return b.String()
}

// serverAddress is a server's address without anything but its scheme, host
// and port: a user name, password, path or query in it is left out.
func serverAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "(not a valid address)"
	}
	return u.Scheme + "://" + u.Host
}

// firstNonEmptyString is the first of vs that is not empty.
func firstNonEmptyString(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}
