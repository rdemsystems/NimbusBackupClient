//go:build darwin

package pbscommon

import (
	"fmt"
	"os/exec"
	"strings"
)

// SleepComputer puts the Mac to sleep at once (pmset sleepnow; the
// background service runs as root). A scheduled wake set before it
// (pmset schedule wake) still wakes it.
func SleepComputer() error {
	if out, err := exec.Command("/usr/bin/pmset", "sleepnow").CombinedOutput(); err != nil {
		return fmt.Errorf("pmset sleepnow: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// HibernateComputer: macOS decides itself when a sleeping Mac writes its
// memory to disk (pmset hibernatemode); there is no separate hibernate.
func HibernateComputer() error {
	return fmt.Errorf("macOS has no separate hibernate: use sleep, and macOS writes the memory to disk when its hibernatemode setting says so")
}

// CanHibernate: not as a separate choice on macOS.
func CanHibernate() HibernateCheck {
	return HibernateCheck{Why: HibernateNone}
}
