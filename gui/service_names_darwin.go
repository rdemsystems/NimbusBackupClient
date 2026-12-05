//go:build darwin

package main

// The background service on macOS is a launchd daemon run as root
// (net.salvanza.service), installed by the macOS service archive into
// /usr/local/libexec/salvanza (/usr/libexec is the system's, and System
// Integrity Protection keeps it closed). Its settings live in
// /Library/Application Support/Salvanza and its logs in /Library/Logs/Salvanza
// (macServiceLogsDir, service_names.go), the places macOS gives a program's
// own files for the whole computer.
var (
	macLaunchdLabel = "net." + product().FileBase + ".service"
	macSettingsDir  = "/Library/Application Support/" + product().Folder
)
