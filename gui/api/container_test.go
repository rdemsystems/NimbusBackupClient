package api

import (
	"errors"
	"os"
	"testing"
)

// Each engine's mark is found; a plain Linux computer (cgroup v2, no marks)
// and the other systems are no container.
func TestDetectContainer(t *testing.T) {
	type world struct {
		files map[string]string
		env   map[string]string
		win   bool
	}
	probe := func(goos string, w world) ContainerProbe {
		return ContainerProbe{
			GOOS:   goos,
			Getenv: func(k string) string { return w.env[k] },
			ReadFile: func(p string) ([]byte, error) {
				if v, ok := w.files[p]; ok {
					return []byte(v), nil
				}
				return nil, os.ErrNotExist
			},
			Exists: func(p string) bool {
				_, ok := w.files[p]
				return ok
			},
			WindowsContainer: func() bool { return w.win },
		}
	}
	plain := map[string]string{"/proc/1/cgroup": "0::/init.scope\n", "/proc/1/environ": "HOME=/\x00TERM=linux\x00"}
	with := func(k, v string) map[string]string {
		m := map[string]string{k: v}
		for a, b := range plain {
			if _, ok := m[a]; !ok {
				m[a] = b
			}
		}
		return m
	}
	cases := []struct {
		name, goos string
		w          world
		want       string
	}{
		{"plain linux", "linux", world{files: plain}, ""},
		{"docker", "linux", world{files: with("/.dockerenv", "")}, "docker"},
		{"podman", "linux", world{files: with("/run/.containerenv", "")}, "podman"},
		{"systemd file", "linux", world{files: with("/run/systemd/container", "lxc\n")}, "lxc"},
		{"own variable", "linux", world{files: plain, env: map[string]string{"container": "systemd-nspawn"}}, "systemd-nspawn"},
		{"process 1", "linux", world{files: with("/proc/1/environ", "HOME=/\x00container=lxc\x00")}, "lxc"},
		{"kubernetes", "linux", world{files: plain, env: map[string]string{"KUBERNETES_SERVICE_HOST": "10.0.0.1"}}, "kubernetes"},
		{"cgroup v1", "linux", world{files: with("/proc/1/cgroup", "12:pids:/docker/0123abc\n")}, "docker"},
		{"odd name", "linux", world{files: plain, env: map[string]string{"container": "a b\n\"c\""}}, "abc"},
		{"windows container", "windows", world{win: true}, "windows container"},
		{"windows", "windows", world{files: with("/.dockerenv", "")}, ""},
		{"macos", "darwin", world{files: with("/.dockerenv", "")}, ""},
	}
	for _, c := range cases {
		if got := probe(c.goos, c.w).Detect(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// The real one runs without trouble wherever the tests run.
	_ = DetectContainer()
}

// The web password: only in an application container; a system container
// (LXC, LXD, a Proxmox CT, systemd-nspawn) has real accounts.
func TestWebPasswordAllowed(t *testing.T) {
	for _, c := range []string{"", "lxc", "lxc-libvirt", "lxd", "systemd-nspawn", "wsl", "container"} {
		if err := WebPasswordAllowed(c); !errors.Is(err, ErrWebPasswordNotHere) {
			t.Errorf("%q: %v", c, err)
		}
		if ApplicationContainer(c) {
			t.Errorf("%q counted as an application container", c)
		}
	}
	for _, c := range []string{"docker", "podman", "libpod", "kubernetes", "kubepods", "containerd", "crio", "oci", "windows container", "Docker"} {
		if err := WebPasswordAllowed(c); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
}
