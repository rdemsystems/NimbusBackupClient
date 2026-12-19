package webui

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// domainCache keeps the domains a computer knows (AdminPolicy.Domains) for
// domainCacheTime, as reading them runs programs.
type domainCache struct {
	read func() map[string]string
	mu   sync.Mutex
	at   time.Time
	m    map[string]string
}

const domainCacheTime = 10 * time.Minute

func (c *domainCache) get() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || time.Since(c.at) > domainCacheTime {
		c.m, c.at = c.read(), time.Now()
		if c.m == nil {
			c.m = map[string]string{}
		}
	}
	return c.m
}

// maxDomains is the most domains read from the system.
const maxDomains = 32

// WinbindDomains asks winbind for the domains it knows, its own and the
// trusted ones, as NetBIOS name to DNS name, both in lower case (wbinfo -m
// --own-domain, then wbinfo -D for each). Without winbind it is empty.
func WinbindDomains(run func(name string, args ...string) (string, error)) map[string]string {
	out := map[string]string{}
	var names []string
	if own, err := run("wbinfo", "--own-domain"); err == nil {
		names = append(names, strings.Fields(own)...)
	} else {
		return out
	}
	if list, err := run("wbinfo", "-m"); err == nil {
		names = append(names, strings.Fields(list)...)
	}
	seen := map[string]bool{}
	for _, n := range names {
		if len(seen) >= maxDomains {
			break
		}
		low := strings.ToLower(n)
		if seen[low] || strings.HasPrefix(n, "-") {
			continue
		}
		seen[low] = true
		info, err := run("wbinfo", "-D", n)
		if err != nil {
			continue
		}
		short, dns := "", ""
		for _, line := range strings.Split(info, "\n") {
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "Name":
				short = strings.ToLower(strings.TrimSpace(v))
			case "Alt_Name":
				dns = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if short != "" && dns != "" && short != dns && !strings.Contains(short, ".") {
			out[short] = dns
		}
	}
	return out
}

// MacDomains is the Active Directory domain a Mac is bound to, as its short
// name (the one node under /Active Directory) to its DNS name (dsconfigad
// -show), in lower case. A Mac with more than one node, or none, gives no
// pair: which short name is which domain's is then not known.
func MacDomains(run func(name string, args ...string) (string, error)) map[string]string {
	out := map[string]string{}
	show, err := run("dsconfigad", "-show")
	if err != nil {
		return out
	}
	dns := ""
	for _, line := range strings.Split(show, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok && strings.TrimSpace(k) == "Active Directory Domain" {
			dns = strings.ToLower(strings.TrimSpace(v))
		}
	}
	nodes, err := run("dscl", "localhost", "-list", "/Active Directory")
	if err != nil || dns == "" {
		return out
	}
	names := strings.Fields(nodes)
	if len(names) == 1 && !strings.Contains(names[0], ".") {
		out[strings.ToLower(names[0])] = dns
	}
	return out
}

// ResolveGroupGID is the number of the group the system knows as name
// (getent group -- name), and whether it knows one.
func ResolveGroupGID(run func(name string, args ...string) (string, error), name string) (uint32, bool) {
	if name == "" || strings.HasPrefix(name, "-") {
		return 0, false
	}
	if _, err := strconv.ParseUint(name, 10, 64); err == nil {
		return 0, false // getent takes digits as a number, not a name
	}
	line, err := run("getent", "group", "--", name)
	if err != nil {
		return 0, false
	}
	f := strings.Split(firstLine(strings.TrimSpace(line)), ":")
	if len(f) < 3 || f[0] == "" {
		return 0, false
	}
	gid, err := strconv.ParseUint(f[2], 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(gid), true
}
