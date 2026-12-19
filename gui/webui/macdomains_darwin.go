//go:build darwin

package webui

import "context"

// macDomains is the Active Directory domain the Mac is bound to, read again
// in the background every 10 minutes.
var macDomains = &domainCache{read: func(ctx context.Context) map[string]string { return MacDomains(domainsRun(ctx)) }}
