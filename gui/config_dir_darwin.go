//go:build darwin

package main

// On macOS the background service keeps the computer's settings, Backup Sets
// and keys in /Library/Application Support/<brand folder> (service_names.go),
// not in /var/lib, which macOS does not have. Set before anything reads it:
// package variables are set before init functions run.
//
// The users' home folders are in /Users: Roll back keeps the safety copies of
// a folder in its owner's home there (rollback_safety_other.go).
func init() {
	sharedConfigDir = macSettingsDir
	homesDirectory = "/Users"
}
