package main

import "testing"

func TestISOReleaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"2.1.0":       projectRepo + "/releases/tag/v2.1.0",
		"v2.1.0":      projectRepo + "/releases/tag/v2.1.0",
		"2.2.0-rc.1":  projectRepo + "/releases/tag/v2.2.0-rc.1",
		"dev":         projectRepo + "/releases/latest",
		"dev-02ea93f": projectRepo + "/releases/latest",
		"":            projectRepo + "/releases/latest",
	} {
		if got := isoReleaseURL(in); got != want {
			t.Errorf("isoReleaseURL(%q) = %q, want %q", in, got, want)
		}
	}
}
