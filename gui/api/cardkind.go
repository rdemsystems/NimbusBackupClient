package api

// Which of the computer's network cards are internal: a container or
// virtual machine network, Tailscale, or another tunnel or VPN (by name, and
// on Windows by the card's description). These are listed with the others
// but are not part of "same network" unless taken in (WebAllow.CardsOn), so
// "same network" means the real network the computer is on. LAN bridges and
// bonds (Proxmox vmbr0, br0, bond0) are real network cards.

import (
	"encoding/json"
	"io/fs"
	"net/netip"
	"os"
	"path"
	"regexp"
	"strings"
)

// The kinds of internal card.
const (
	CardContainer = "container"
	CardVM        = "vm"
	CardVPN       = "vpn"
	CardTailscale = "tailscale"
)

var cardKindLabel = map[string]string{
	CardContainer: "container network",
	CardVM:        "virtual machine network",
	CardVPN:       "tunnel or VPN",
	CardTailscale: "Tailscale",
}

// vpnName is a tunnel or VPN card's name: tun0, tap0, wg0, zt..., utun3,
// ppp0 (Proxmox's VM taps, tap100i0, carry no address anyway).
var vpnName = regexp.MustCompile(`^(tun|tap|wg|zt|utun|ppp|ipsec|gre|nordlynx|proton)`)

// cardKindFromDescription is the kind of a Windows adapter from its
// description ("" when it says nothing): OpenVPN's TAP and data channel
// adapters, WireGuard and Wintun ones, Tailscale's.
func cardKindFromDescription(desc string) string {
	d := strings.ToLower(desc)
	switch {
	case d == "":
		return ""
	case strings.Contains(d, "tailscale"):
		return CardTailscale
	case strings.Contains(d, "wireguard"), strings.Contains(d, "wintun"), strings.Contains(d, "openvpn"),
		strings.Contains(d, "tap-windows"), strings.Contains(d, "tap-win32"), strings.Contains(d, "zerotier"):
		return CardVPN
	}
	return ""
}

var (
	// cardLAN are names of real network cards, bridges and bonds, never
	// taken as internal from a mark.
	cardLAN = regexp.MustCompile(`^(vmbr\d+.*|br\d+.*|bond\d+.*|eth\d+.*|en[a-z0-9]+|wl[a-z0-9]+|wlan\d+)$`)
	// dockerBridge is a Docker network's own bridge: br- and 12 hex digits.
	dockerBridge = regexp.MustCompile(`^br-[0-9a-f]{12}$`)
	// macVMBridge is a macOS virtual machine network (bridge100 and on).
	macVMBridge = regexp.MustCompile(`^bridge1\d\d$`)
)

// Name beginnings (lower case) of internal cards.
var (
	containerPrefixes = []string{"docker", "podman", "cni", "veth", "lxcbr", "lxdbr", "incusbr", "flannel", "cali",
		"weave", "kube-", "cilium", "nerdctl"}
	vmPrefixes = []string{"virbr", "vnet", "vboxnet", "virtualbox host-only", "vmnet", "vmware network adapter"}
)

// CardKind is the kind of the card named name with range r: CardContainer,
// CardVM or CardTailscale for an internal card, empty for a real one. It
// goes by the name, then by marks (from readCardMarks: the bridges Podman,
// CNI and libvirt set up, and bridges whose every port is a container's).
func CardKind(name string, r netip.Prefix, marks map[string]string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if strings.Contains(n, "tailscale") {
		return CardTailscale
	}
	if strings.HasPrefix(n, "utun") && inTailscale(r) {
		return CardTailscale
	}
	if vpnName.MatchString(n) {
		return CardVPN
	}
	if k := cardKindFromDescription(name); k != "" {
		// Windows names some adapters after their driver.
		return k
	}
	if cardLAN.MatchString(n) {
		return ""
	}
	if dockerBridge.MatchString(n) {
		return CardContainer
	}
	if macVMBridge.MatchString(n) {
		return CardVM
	}
	// Windows Hyper-V switches: only those named here are internal (an
	// external switch is the LAN card).
	if strings.HasPrefix(n, "vethernet") {
		switch {
		case strings.HasPrefix(n, "vethernet (nat)"), strings.HasPrefix(n, "vethernet (dockernat)"):
			return CardContainer
		case strings.HasPrefix(n, "vethernet (wsl"), strings.HasPrefix(n, "vethernet (default switch)"):
			return CardVM
		}
		return marks[name]
	}
	for _, p := range containerPrefixes {
		if strings.HasPrefix(n, p) {
			return CardContainer
		}
	}
	for _, p := range vmPrefixes {
		if strings.HasPrefix(n, p) {
			return CardVM
		}
	}
	return marks[name]
}

// inTailscale reports whether r is within the ranges Tailscale gives.
func inTailscale(r netip.Prefix) bool {
	for _, s := range TailscaleRanges {
		t := netip.MustParsePrefix(s)
		if r.IsValid() && t.Bits() <= r.Bits() && t.Contains(r.Addr()) {
			return true
		}
	}
	return false
}

// readCardMarks reads, on Linux, which bridges container and virtual
// machine software has set up. Elsewhere it finds nothing.
func readCardMarks() map[string]string {
	return cardMarks(os.DirFS("/"))
}

// libvirtBridge is the bridge a libvirt network sets up, and
// libvirtHostBridge a network that uses a bridge of the host (a LAN one).
var (
	libvirtBridge     = regexp.MustCompile(`<bridge\s[^>]*name=['"]([^'"]+)['"]`)
	libvirtHostBridge = regexp.MustCompile(`<forward\s[^>]*mode=['"](bridge|passthrough|private|vepa|hostdev)['"]`)
)

// cardMarks reads the marks from the files under root (a computer's /).
func cardMarks(root fs.FS) map[string]string {
	marks := map[string]string{}
	// Podman (netavark): /etc/containers/networks/*.json.
	for _, f := range globFiles(root, "etc/containers/networks", ".json") {
		var n struct {
			Interface string `json:"network_interface"`
		}
		if json.Unmarshal(f, &n) == nil && n.Interface != "" {
			marks[n.Interface] = CardContainer
		}
	}
	// CNI (older Podman, Kubernetes): "bridge" in /etc/cni/net.d.
	for _, ext := range []string{".conflist", ".conf"} {
		for _, f := range globFiles(root, "etc/cni/net.d", ext) {
			var v any
			if json.Unmarshal(f, &v) == nil {
				cniBridges(v, marks)
			}
		}
	}
	// libvirt: its own networks (NAT, routed, isolated), not those that use
	// a bridge of the host.
	for _, dir := range []string{"etc/libvirt/qemu/networks", "run/libvirt/network", "var/run/libvirt/network"} {
		for _, f := range globFiles(root, dir, ".xml") {
			s := string(f)
			if libvirtHostBridge.MatchString(s) {
				continue
			}
			if m := libvirtBridge.FindStringSubmatch(s); m != nil {
				marks[m[1]] = CardVM
			}
		}
	}
	// A Linux bridge whose every port is a container's (veth): Docker
	// networks with a name of their own, and the like.
	if ifs, err := fs.ReadDir(root, "sys/class/net"); err == nil {
		for _, ifc := range ifs {
			ports, err := fs.ReadDir(root, path.Join("sys/class/net", ifc.Name(), "brif"))
			if err != nil || len(ports) == 0 {
				continue
			}
			all := true
			for _, p := range ports {
				if !strings.HasPrefix(p.Name(), "veth") {
					all = false
				}
			}
			if all {
				if _, ok := marks[ifc.Name()]; !ok {
					marks[ifc.Name()] = CardContainer
				}
			}
		}
	}
	return marks
}

// cniBridges marks every "bridge" named in a CNI file.
func cniBridges(v any, marks map[string]string) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && k == "bridge" && s != "" {
				marks[s] = CardContainer
				continue
			}
			cniBridges(x, marks)
		}
	case []any:
		for _, x := range t {
			cniBridges(x, marks)
		}
	}
}

// globFiles reads the files in dir ending in ext (small ones only).
func globFiles(root fs.FS, dir, ext string) [][]byte {
	ents, err := fs.ReadDir(root, dir)
	if err != nil {
		return nil
	}
	var out [][]byte
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ext) {
			continue
		}
		if info, err := e.Info(); err != nil || info.Size() > 1<<20 {
			continue
		}
		if b, err := fs.ReadFile(root, path.Join(dir, e.Name())); err == nil {
			out = append(out, b)
		}
	}
	return out
}
