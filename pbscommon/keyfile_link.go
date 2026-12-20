package pbscommon

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
)

// keyLinksRefused: RefuseKeyFileLinks.
var keyLinksRefused atomic.Bool

// RefuseKeyFileLinks makes ReadKeyFile, LoadKeyConfig and CheckKeyFileNotLink
// refuse a key file that is a symbolic link or a junction. The background
// service sets it: it reads its keys as the computer itself, so a link put in
// place of a key file could make it read a file on another computer, and sign
// in there as the computer. The app and the command line leave it off: they
// read a key with their user's own rights, where a link leads only where that
// user may go, and a key kept behind a link (a synced folder, a dotfile
// manager) is a real setup there.
func RefuseKeyFileLinks(on bool) { keyLinksRefused.Store(on) }

// KeyFileLinksRefused reports whether RefuseKeyFileLinks is on.
func KeyFileLinksRefused() bool { return keyLinksRefused.Load() }

// ErrKeyFileLink is a key file that is a link, while links are refused.
var ErrKeyFileLink = errors.New("a key file is read only as a plain file, not as a symbolic link or junction")

// ReadKeyFile reads the key file at path. With RefuseKeyFileLinks on, a file
// that is a symbolic link or a junction is refused: it is opened without
// following it (O_NOFOLLOW, FILE_FLAG_OPEN_REPARSE_POINT), so a link swapped
// in after a check is refused too, and what it points to is never reached.
func ReadKeyFile(path string) ([]byte, error) {
	if !keyLinksRefused.Load() {
		return os.ReadFile(path) // #nosec G304 -- the key file the settings name
	}
	return readKeyFileNoFollow(path)
}

// CheckKeyFileNotLink says whether path, with RefuseKeyFileLinks on, is a
// symbolic link or a junction (ErrKeyFileLink), without following it. A path
// with nothing there, or links allowed, is no error: for a check before a key
// file is made, locked down or looked at.
func CheckKeyFileNotLink(path string) error {
	if !keyLinksRefused.Load() || path == "" {
		return nil
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	if isLinkEntry(path, fi) {
		return keyFileLinkError(path)
	}
	return nil
}

func keyFileLinkError(path string) error {
	return fmt.Errorf("%s: %w", path, ErrKeyFileLink)
}
