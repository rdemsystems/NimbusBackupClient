//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// serviceProgram is the service's name in the service manager.
const serviceProgram = "salvanza-svc"

// serviceManagerRunning asks the service manager whether the service runs
// (or is starting or stopping): known is false when it cannot be asked. Only
// the right to connect and to query the status is asked for, which any
// user has.
func serviceManagerRunning() (running, known bool) {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false, false
	}
	defer func() { _ = windows.CloseServiceHandle(scm) }()
	name, err := windows.UTF16PtrFromString(serviceProgram)
	if err != nil {
		return false, false
	}
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return false, true
		}
		return false, false
	}
	defer func() { _ = windows.CloseServiceHandle(h) }()
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(h, &st); err != nil {
		return false, false
	}
	return st.CurrentState != windows.SERVICE_STOPPED, true
}
