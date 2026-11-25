//go:build windows

package main

import "golang.org/x/sys/windows"

// openProcessToken opens this process's own access token for querying.
//
// windows.GetCurrentProcessToken is the pseudo-handle -4, which only Windows 8
// and later understand: on Windows 7 and Server 2008 R2 every call with it
// fails with "The handle is invalid" (found on the Windows 7 build, 25/11/2026:
// a new encryption key could not be locked down, and Roll back could not make
// its safety folder). OpenProcessToken works on every version. The caller
// closes the token.
func openProcessToken() (windows.Token, error) {
	var t windows.Token
	err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &t)
	return t, err
}

// processTokenUser is the account this process runs as.
func processTokenUser() (*windows.Tokenuser, error) {
	t, err := openProcessToken()
	if err != nil {
		return nil, err
	}
	defer func() { _ = t.Close() }()
	return t.GetTokenUser()
}
