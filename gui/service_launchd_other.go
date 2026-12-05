//go:build service && !darwin

package main

import "github.com/kardianos/service"

// platformServiceConfig: Windows and Linux keep the names set in main
// (service_launchd_darwin.go has the macOS job).
func platformServiceConfig(*service.Config) {}
