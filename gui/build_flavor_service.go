//go:build service

package main

import "pbscommon"

// serviceBuild is true in the background service program (salvanza-svc).
const serviceBuild = true

// The service reads its keys as the computer itself: a key file that is a
// symbolic link or a junction is refused (pbscommon.RefuseKeyFileLinks,
// serviceKeyFileCheck), so a link put in place of one cannot make it read,
// and sign in to, another computer.
func init() { pbscommon.RefuseKeyFileLinks(true) }
