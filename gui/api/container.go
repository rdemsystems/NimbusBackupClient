package api

import (
	"errors"
	"os"
	"runtime"
	"strings"
)

// The web password (WebAuthPassword) is for a container, where the
// computer's accounts mean nothing. On a normal install the computer's own
// administrators sign in with their own accounts, which the computer checks
// (its lockouts, expiry and policies apply), so the web password is refused
// there: one shared password would bypass all of that.

// ContainerProbe is what Detect looks at: this computer (SystemProbe), or a
// test's stand-ins.
type ContainerProbe struct {
	GOOS     string
	Getenv   func(string) string
	ReadFile func(string) ([]byte, error)
	Exists   func(string) bool
	// WindowsContainer reports a Windows container (the ContainerType value
	// under HKLM\SYSTEM\CurrentControlSet\Control, which only they have).
	WindowsContainer func() bool
}

// SystemProbe looks at the computer this program runs on.
func SystemProbe() ContainerProbe {
	return ContainerProbe{
		GOOS:     runtime.GOOS,
		Getenv:   os.Getenv,
		ReadFile: os.ReadFile,
		Exists: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
		WindowsContainer: windowsContainer,
	}
}

// DetectContainer names the container this program runs in, "" when it
// finds none.
func DetectContainer() string { return SystemProbe().Detect() }

// Detect names the container (docker, podman, lxc, kubernetes, a Windows
// container and so on), "" when there is none to be seen. On Linux it looks
// at the marks the container engines leave: /.dockerenv (Docker),
// /run/.containerenv (Podman), /run/systemd/container and the container
// variable of the program or of process 1 (systemd's convention, which
// LXC, Podman and systemd-nspawn follow), a Kubernetes pod's variables, and
// process 1's control groups (cgroup v1 names the engine there).
func (p ContainerProbe) Detect() string {
	switch p.GOOS {
	case "windows":
		if p.WindowsContainer != nil && p.WindowsContainer() {
			return "windows container"
		}
		return ""
	case "linux":
	default:
		return ""
	}
	if p.Exists != nil {
		if p.Exists("/.dockerenv") {
			return "docker"
		}
		if p.Exists("/run/.containerenv") {
			return "podman"
		}
	}
	read := func(path string) string {
		if p.ReadFile == nil {
			return ""
		}
		b, err := p.ReadFile(path)
		if err != nil {
			return ""
		}
		return string(b)
	}
	if v := strings.TrimSpace(read("/run/systemd/container")); v != "" {
		return containerName(v)
	}
	if p.Getenv != nil {
		if v := strings.TrimSpace(p.Getenv("container")); v != "" {
			return containerName(v)
		}
	}
	for _, kv := range strings.Split(read("/proc/1/environ"), "\x00") {
		if v, ok := strings.CutPrefix(kv, "container="); ok && strings.TrimSpace(v) != "" {
			return containerName(v)
		}
	}
	if p.Getenv != nil && p.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return "kubernetes"
	}
	cg := read("/proc/1/cgroup")
	for _, w := range []string{"kubepods", "docker", "libpod", "containerd", "lxc"} {
		if strings.Contains(cg, w) {
			return w
		}
	}
	return ""
}

// containerName keeps a container's name short and plain: it goes into the
// service's log.
func containerName(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if b.Len() >= 32 {
			break
		}
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "container"
	}
	return b.String()
}

// ApplicationContainer reports whether container (as Detect names it) is an
// application container: Docker, Podman, Kubernetes (and the engines under
// it: containerd, CRI-O, OCI) or a Windows container. These hold one
// program and have no accounts of their own that mean anything, and usually
// a network of their own behind the engine's NAT. A system container (LXC,
// LXD, a Proxmox CT, systemd-nspawn) is a whole computer with real accounts
// and its own address on the network, so it counts as a computer.
func ApplicationContainer(container string) bool {
	switch strings.ToLower(strings.TrimSpace(container)) {
	case "docker", "podman", "libpod", "kubernetes", "kubepods", "containerd", "crio", "cri-o", "oci", "windows container":
		return true
	}
	return false
}

// DetectApplicationContainer names the application container this program
// runs in ("" for none, and for a system container).
func DetectApplicationContainer() string {
	if c := DetectContainer(); ApplicationContainer(c) {
		return c
	}
	return ""
}

// ErrWebPasswordNotHere refuses the web password outside an application
// container.
var ErrWebPasswordNotHere = errors.New("sign-in with the web password is only for an application container (Docker, Podman, Kubernetes, a Windows container), where the computer's accounts mean nothing: " +
	"on this computer, a system container (LXC, LXD, a Proxmox CT, systemd-nspawn) included, its administrators sign in with their own accounts (salvanza-cli webui on -auth system)")

// WebPasswordAllowed says whether the web password may be the sign-in:
// only in an application container (container is what DetectContainer
// found), never on a computer with accounts of its own, a system container
// included, even one whose accounts this build cannot check (there nobody
// can sign in outside an application container).
func WebPasswordAllowed(container string) error {
	if ApplicationContainer(container) {
		return nil
	}
	return ErrWebPasswordNotHere
}
