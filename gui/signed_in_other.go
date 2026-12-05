//go:build !windows && !linux && !darwin

package main

func platformSignedInSessions() (map[string]bool, bool) { return nil, false }
