//go:build !linux && !darwin

package main

// mountPlaces: on Windows the drives (listRoots) are the places already.
func mountPlaces() []mountPlace { return nil }

// accountShareNotes: on Windows the account's mapped drives are places
// (sharePlaces), with nothing more to note.
func accountShareNotes(account string) []DirEntry { return nil }

func mountAccessError(path string, err error) error { return err }
