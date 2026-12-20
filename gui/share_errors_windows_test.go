//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The usual failures on a share are said in words, the error kept for
// errors.Is; a failure already worded is not worded twice.
func TestShareIOErrorWords(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{windows.ERROR_DISK_FULL, "the network share is full"},
		{&os.PathError{Op: "write", Path: `\\nas\s\f`, Err: windows.ERROR_HANDLE_DISK_FULL}, "the network share is full"},
		{fmt.Errorf("writing f: %w", windows.ERROR_NETNAME_DELETED), "the connection to it was lost"},
		{windows.ERROR_BAD_NETPATH, "cannot be reached"},
		{windows.ERROR_SEM_TIMEOUT, "cannot be reached"},
		{windows.ERROR_LOGON_FAILURE, "refused the saved network share login"},
		{windows.ERROR_ACCESS_DENIED, "access is denied to the saved network share login"},
		{&os.PathError{Op: "open", Path: `\\nas\s\x`, Err: windows.ERROR_PATH_NOT_FOUND}, "the folder was not found on the network share"},
	} {
		got := shareIOError(`\\nas\s\x`, c.err)
		if !strings.Contains(got.Error(), c.want) || !strings.Contains(got.Error(), `\\nas\s`) || !errors.Is(got, c.err) {
			t.Errorf("%v: %v (want %q)", c.err, got, c.want)
		}
		if again := shareIOError(`\\nas\s\x`, got); again.Error() != got.Error() {
			t.Errorf("worded twice: %v", again)
		}
		if local := shareIOError(`C:\x`, c.err); local != c.err {
			t.Errorf("a local path was worded: %v", local)
		}
	}
	other := errors.New("something else")
	if got := shareIOError(`\\nas\s\x`, other); got != other {
		t.Errorf("an unknown failure was worded: %v", got)
	}
}
