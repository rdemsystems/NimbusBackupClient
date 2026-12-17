//go:build service

package main

import "sync/atomic"

// eventSink receives the service's events: the web interface's page, when it
// runs (web_service.go).
type eventSink struct {
	fn func(name string, data ...interface{})
}

var serviceEventSink atomic.Pointer[eventSink]

// emitEvent: the service has no window to send events to; the web
// interface's page gets them instead.
func (a *App) emitEvent(name string, data ...interface{}) {
	if s := serviceEventSink.Load(); s != nil {
		s.fn(name, data...)
	}
}
