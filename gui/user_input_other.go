//go:build !windows && !linux && !darwin

package main

import "time"

func platformLastUserInput() (time.Time, bool) { return time.Time{}, false }
