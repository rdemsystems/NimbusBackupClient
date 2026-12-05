//go:build service && darwin

package main

// The background service on macOS: a launchd daemon run as root, the
// counterpart of the systemd unit on Linux. "salvanza-svc -service install"
// writes /Library/LaunchDaemons/net.salvanza.service.plist from the template
// below; the service archive's install.sh does that and loads it.
//
// The job starts at boot (RunAtLoad) and launchd starts it again when it
// stops with an error, after a minute (KeepAlive with SuccessfulExit false and
// ThrottleInterval 60, as Restart=on-failure and RestartSec=60 in the unit).
// ExitTimeOut gives a running backup 90 seconds to stop (TimeoutStopSec=90).
// ProcessType Standard: a daemon left to launchd's default may be given the
// low CPU and disk priority of background work.
//
// Standard output carries only the protocol's debugging chatter (the service
// logs what matters to its own files), and nothing would ever trim a file of
// it, so it goes to /dev/null. Standard error, a few lines each start and a
// line a run, keeps what goes wrong before the logs are open (a panic).

import (
	_ "embed"

	"github.com/kardianos/service"
)

//go:embed initscripts/service.launchd.plist
var launchdPlistTemplate string

// platformServiceConfig names the launchd job and its log folder.
func platformServiceConfig(c *service.Config) {
	c.Name = macLaunchdLabel
	c.Description = "Runs scheduled backups to Proxmox Backup Server"
	c.Option = service.KeyValue{
		"LaunchdConfig": launchdPlistTemplate,
		// launchd's own file for the program's standard error
		// (<label>.err.log), beside the service's logs.
		"LogDirectory": macServiceLogsDir,
	}
}
