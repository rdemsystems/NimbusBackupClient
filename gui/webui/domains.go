package webui

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

// domainCache keeps the domains a computer knows (AdminPolicy.Domains), as
// reading them runs programs. A copy older than domainCacheTime is read
// again in the background while the last good copy is served; only the
// very first sign-in waits for a read, and never longer than
// domainReadLimit. The lock is never held while the programs run. A read
// that does not finish within domainReadLimit (or gives nothing) keeps the
// last good copy and is tried again after domainRetry.
type domainCache struct {
	read func(ctx context.Context) map[string]string
	mu   sync.Mutex
	due  time.Time
	m    map[string]string
	// done is closed when the running read ends; nil when none runs.
	done chan struct{}
	// limit is domainReadLimit (tests set less).
	limit time.Duration
}

const (
	domainCacheTime = 10 * time.Minute
	domainRetry     = time.Minute
	// domainReadLimit bounds one whole read (every program it runs).
	domainReadLimit = 5 * time.Second
)

func (c *domainCache) readLimit() time.Duration {
	if c.limit > 0 {
		return c.limit
	}
	return domainReadLimit
}

// domainsRun is how WinbindDomains and MacDomains run their programs within
// ctx.
func domainsRun(ctx context.Context) func(string, ...string) (string, error) {
	return func(name string, args ...string) (string, error) { return RunCommandContext(ctx, name, args...) }
}

func (c *domainCache) get() map[string]string {
	c.mu.Lock()
	if c.done == nil && !time.Now().Before(c.due) {
		c.done = make(chan struct{})
		go c.refresh(c.done)
	}
	m, done := c.m, c.done
	c.mu.Unlock()
	if m == nil && done != nil {
		t := time.NewTimer(c.readLimit() + time.Second)
		select {
		case <-done:
		case <-t.C:
		}
		t.Stop()
		c.mu.Lock()
		m = c.m
		c.mu.Unlock()
	}
	if m == nil {
		m = map[string]string{}
	}
	return m
}

// refresh reads the domains once, for get.
func (c *domainCache) refresh(done chan struct{}) {
	var m map[string]string
	ok := false
	defer func() {
		if recover() != nil {
			ok = false // a read that fails this way keeps the last copy too
		}
		c.mu.Lock()
		if ok {
			c.m, c.due = m, time.Now().Add(domainCacheTime)
		} else {
			c.due = time.Now().Add(domainRetry)
		}
		c.done = nil
		c.mu.Unlock()
		close(done)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), c.readLimit())
	defer cancel()
	m = c.read(ctx)
	ok = m != nil && ctx.Err() == nil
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
// -show), in lower case. The node is there with "All Domains" (any domain
// in the forest) on or off; tested both ways. A Mac with more than one
// node, or none, gives no pair: which short name is which domain's is then
// not known. Nor does a Mac bound to a domain other than its forest's root:
// the node may then carry the forest's name, not the domain's.
func MacDomains(run func(name string, args ...string) (string, error)) map[string]string {
	out := map[string]string{}
	show, err := run("dsconfigad", "-show")
	if err != nil {
		return out
	}
	dns, forest := "", ""
	for _, line := range strings.Split(show, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "Active Directory Domain":
			dns = strings.ToLower(strings.TrimSpace(v))
		case "Active Directory Forest":
			forest = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if dns == "" || forest != dns {
		return out
	}
	nodes, err := run("dscl", "localhost", "-list", "/Active Directory")
	if err != nil {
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
