//go:build !service

package main

import "github.com/salvanza/salvanza_client/gui/api"

// The web interface runs in the background service only (web_service.go).
func startServiceWeb(*App, *api.Server) {}

func stopServiceWeb() {}
