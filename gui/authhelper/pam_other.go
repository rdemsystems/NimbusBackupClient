//go:build !(linux && (amd64 || arm64))

package main

import (
	"runtime"

	"github.com/salvanza/salvanza_client/gui/authproto"
)

// check: PAM is loaded only on Linux on amd64 and arm64 (purego's
// platforms); elsewhere the service checks /etc/shadow.
func check(authproto.Request) authproto.Response {
	return authproto.Response{Result: authproto.ResultUnavailable,
		Message: "PAM is not supported by this build (" + runtime.GOOS + "/" + runtime.GOARCH + ")"}
}
