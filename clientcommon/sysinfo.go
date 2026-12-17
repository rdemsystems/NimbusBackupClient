package clientcommon

// The system header of a debug log: what a tester's report needs to know
// about the computer before anything else. Only facts about the system: no
// user names, host names, addresses or settings.

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// SystemReport is the system header: one "name: value" line each. product
// and version name the program; sources are the folders a run backs up (their
// file system types are listed), none for a header without a run.
func SystemReport(product, version string, sources []string) []string {
	if version == "" {
		version = "(no version)"
	}
	lines := []string{
		fmt.Sprintf("Program: %s %s%s, built with %s", product, version, buildCommit(), runtime.Version()),
		"Operating system: " + osName(),
		"Kernel: " + kernelVersion(),
		fmt.Sprintf("Architecture: %s/%s, %d CPUs", runtime.GOOS, runtime.GOARCH, runtime.NumCPU()),
	}
	if c := containerKind(); c != "" {
		lines = append(lines, "Container: yes, "+c)
	} else {
		lines = append(lines, "Container: no")
	}
	if v := synologyVersion(); v != "" {
		lines = append(lines, "Synology DSM: "+v)
	}
	if v := qnapVersion(); v != "" {
		lines = append(lines, "QNAP QTS: "+v)
	}
	lines = append(lines, "Time zone: "+timeZone(), "Locale: "+locale())
	for _, s := range sources {
		lines = append(lines, fmt.Sprintf("File system of %s: %s", s, FileSystemOf(s)))
	}
	return lines
}

// fsLookupTimeout is how long FileSystemOf waits for the system's answer: a
// share whose server is gone can keep a lookup waiting for minutes.
var fsLookupTimeout = 3 * time.Second

// fileSystemLookup is fileSystemOf; a test puts one that does not answer.
var fileSystemLookup = fileSystemOf

// FileSystemOf names the file system path is on (its type, and where it is
// mounted or which volume it is). A network path (\\server\share or
// //server/share) is not looked up, and a lookup that takes longer than
// fsLookupTimeout is given up (it goes on in the background).
func FileSystemOf(path string) string {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return "a network share (not looked up)"
	}
	lookup := fileSystemLookup
	done := make(chan string, 1)
	go func() { done <- lookup(path) }()
	select {
	case s := <-done:
		return s
	case <-time.After(fsLookupTimeout):
		return fmt.Sprintf("unknown (no answer in %s: a network share that does not answer?)", fsLookupTimeout)
	}
}

// buildCommit is ", commit <hash>" from the build's version control stamp,
// or "" when the build has none.
func buildCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	rev, modified := "", false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if rev == "" {
		return ""
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if modified {
		rev += " with local changes"
	}
	return " (commit " + rev + ")"
}

// timeZone is the system's zone, its abbreviation and offset now, and TZ
// when set.
func timeZone() string {
	name, off := time.Now().Zone()
	zone := systemZone()
	if zone == "" {
		zone = "unknown"
	}
	s := fmt.Sprintf("%s (%s, UTC%+03d:%02d)", zone, name, off/3600, abs(off%3600)/60)
	if tz := os.Getenv("TZ"); tz != "" {
		s += ", TZ=" + tz
	}
	return s
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// locale is the locale environment, and the system's own on Windows.
func locale() string {
	var parts []string
	for _, k := range []string{"LC_ALL", "LC_CTYPE", "LANG", "LANGUAGE"} {
		if v := os.Getenv(k); v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	if s := systemLocale(); s != "" {
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return "not set"
	}
	return strings.Join(parts, ", ")
}

// keyValues reads a file of key=value lines (quotes taken off), such as
// /etc/os-release or Synology's VERSION; nil when it cannot be read.
func keyValues(path string) map[string]string {
	f, err := os.Open(path) // #nosec G304 -- fixed system files
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out
}

// synologyVersion is the DSM version from /etc.defaults/VERSION.
func synologyVersion() string {
	return synologyVersionFrom(keyValues("/etc.defaults/VERSION"))
}

func synologyVersionFrom(kv map[string]string) string {
	if kv == nil {
		return ""
	}
	v := kv["productversion"]
	if v == "" {
		v = strings.TrimSpace(kv["majorversion"] + "." + kv["minorversion"])
		if v == "." {
			return ""
		}
	}
	if b := kv["buildnumber"]; b != "" {
		v += " build " + b
	}
	if s := kv["smallfixnumber"]; s != "" && s != "0" {
		v += " update " + s
	}
	return v
}

// qnapVersion is the QTS version from /etc/config/uLinux.conf ([System]).
func qnapVersion() string {
	f, err := os.Open("/etc/config/uLinux.conf")
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	return qnapVersionFrom(bufio.NewScanner(f))
}

func qnapVersionFrom(sc *bufio.Scanner) string {
	section, version, build := "", "", ""
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.Trim(line, "[]")
			continue
		}
		if section != "System" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Version":
			version = strings.TrimSpace(v)
		case "Build Number":
			build = strings.TrimSpace(v)
		}
	}
	if version != "" && build != "" {
		version += " build " + build
	}
	return version
}

// containerKind names the container this runs in, "" for none: Docker,
// Podman, LXC, Kubernetes, or what the environment says.
func containerKind() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return "Docker"
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return "Podman"
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "Kubernetes"
	}
	if v := os.Getenv("container"); v != "" {
		return v
	}
	if data, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(data)
		for _, k := range []string{"docker", "kubepods", "lxc", "libpod"} {
			if strings.Contains(s, k) {
				return k
			}
		}
	}
	return ""
}
