//go:build service && !windows

package main

// Only Windows gets a firewall rule: elsewhere the manuals say which port to
// open (ufw, firewalld, the macOS application firewall).

func systemFirewall() firewallAPI { return nil }
