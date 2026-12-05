package main

import (
	"regexp"
	"strings"
)

// releaseVersion matches a released version as the release build stamps it
// (2.1.0, v2.1.0, 2.1.0-rc.1), not a dev build (dev, dev-02ea93f).
var releaseVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-rc\.\d+)?$`)

// isoReleaseURL is the page Tools > Download Bare Metal Restore ISO opens:
// the release of this version of the app, whose ISO restores what this
// version writes (an encrypted backup compressed by 2.1 needs a 2.1 ISO), or
// for a dev build the latest release. A release that did not change the ISO
// links to the earlier release's in its notes.
func isoReleaseURL(version string) string {
	v := strings.TrimSpace(version)
	if releaseVersion.MatchString(v) {
		return projectRepo + "/releases/tag/v" + strings.TrimPrefix(v, "v")
	}
	return projectRepo + "/releases/latest"
}
