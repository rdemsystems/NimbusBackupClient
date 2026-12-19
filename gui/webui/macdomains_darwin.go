//go:build darwin

package webui

// macDomains is the Active Directory domain the Mac is bound to, read at
// most every 10 minutes.
var macDomains = &domainCache{read: func() map[string]string { return MacDomains(RunCommand) }}
