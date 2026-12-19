//go:build windows

package webui

import "os/exec"

// ownProcessGroup: nothing on Windows, which has no PAM helper.
func ownProcessGroup(*exec.Cmd) {}
