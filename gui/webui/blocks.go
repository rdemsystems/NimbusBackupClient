package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// Automatic blocks: an address that reaches the limit of incorrect
// passwords (the address's own pause, or the stop before pam_faillock's
// lock) is blocked from signing in for a while (Options.BlockTime). A
// blocked address gets a plain 403 page for the sign-in page and every
// request without a session; a browser already signed in from it carries
// on, so an administrator who mistyped elsewhere is not cut off mid-task.
// The blocks are kept in a file (BlockList), so a restart keeps them.

// DefaultBlockTime is how long an address is blocked when pam_faillock is
// not in the rules and no time is set.
const DefaultBlockTime = 20 * time.Minute

// MaxBlockTime is the longest an automatic block lasts (api.MaxBlockMinutes).
const MaxBlockTime = 7 * 24 * time.Hour

// maxBlocks is how many blocks are kept at most; past it the one ending
// soonest makes room.
const maxBlocks = 4096

// Block is one automatic block.
type Block struct {
	// Addr is the one address blocked.
	Addr   string    `json:"addr"`
	Since  time.Time `json:"since"`
	Until  time.Time `json:"until"`
	Reason string    `json:"reason"`
}

// BlockList is the automatic blocks, kept in a file readable by the
// service's account only.
type BlockList struct {
	mu   sync.Mutex
	path string
	now  func() time.Time
	m    map[netip.Prefix]Block
	log  *AccessLog
	// debug is told when the file cannot be written.
	debug func(string)
	// lifted is told of each block Remove lifts (OnLifted).
	lifted func(addr string)
}

// blockKey is what a block covers for ip: that one address, IPv6 too. The
// page is meant for the local network, where an IPv6 /64 can hold every
// computer, the administrator's included; wider blocks are the deny list's.
func blockKey(ip netip.Addr) netip.Prefix {
	ip = ip.Unmap().WithZone("")
	return netip.PrefixFrom(ip, ip.BitLen())
}

// blockString is how a block's address is shown and kept.
func blockString(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// LoadBlockList reads the blocks kept in path ("" keeps them in memory
// only), leaving out those that have ended. A missing file is no blocks; a
// file that cannot be read is reported, with no blocks.
func LoadBlockList(path string, now func() time.Time, log *AccessLog, debug func(string)) (*BlockList, error) {
	if now == nil {
		now = time.Now
	}
	b := &BlockList{path: path, now: now, m: map[netip.Prefix]Block{}, log: log, debug: debug}
	if path == "" {
		return b, nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the service's own state file in its settings folder
	if errors.Is(err, os.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	var list []Block
	if err := json.Unmarshal(data, &list); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	t := now()
	for _, e := range list {
		p, err := netip.ParsePrefix(e.Addr)
		if err != nil {
			a, aerr := netip.ParseAddr(e.Addr)
			if aerr != nil {
				continue
			}
			p = blockKey(a)
		}
		if !e.Until.After(t) || len(b.m) >= maxBlocks {
			continue
		}
		p = blockKey(p.Addr())
		e.Addr = blockString(p)
		b.m[p] = e
	}
	return b, nil
}

// SetLog sets the access log the ends of blocks go to.
func (b *BlockList) SetLog(log *AccessLog) {
	b.mu.Lock()
	b.log = log
	b.mu.Unlock()
}

// Blocked reports whether ip is blocked now, and the block.
func (b *BlockList) Blocked(ip netip.Addr) (Block, bool) {
	if b == nil || !ip.IsValid() {
		return Block{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked()
	e, ok := b.m[blockKey(ip)]
	return e, ok
}

// Add blocks ip for d with reason. It returns the block and whether it is
// new: an address blocked already keeps the later end.
func (b *BlockList) Add(ip netip.Addr, d time.Duration, reason string) (Block, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked()
	key := blockKey(ip)
	now := b.now()
	if e, ok := b.m[key]; ok {
		if until := now.Add(d); until.After(e.Until) {
			e.Until = until
			b.m[key] = e
			b.saveLocked()
		}
		return e, false
	}
	for len(b.m) >= maxBlocks {
		var soonest netip.Prefix
		first := true
		for k, e := range b.m {
			if first || e.Until.Before(b.m[soonest].Until) {
				soonest, first = k, false
			}
		}
		delete(b.m, soonest)
	}
	e := Block{Addr: blockString(key), Since: now, Until: now.Add(d), Reason: reason}
	b.m[key] = e
	b.saveLocked()
	return e, true
}

// Remove lifts the blocks that cover addr (an address, a range or "all"),
// logging each with by (who lifted it). It returns those lifted.
func (b *BlockList) Remove(addr, by string) ([]Block, error) {
	addr = strings.TrimSpace(addr)
	var match func(netip.Prefix) bool
	switch {
	case strings.EqualFold(addr, "all"):
		match = func(netip.Prefix) bool { return true }
	case strings.Contains(addr, "/"):
		p, err := netip.ParsePrefix(addr)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or a range", addr)
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), unmapBits(p)).Masked()
		match = func(k netip.Prefix) bool { return p.Overlaps(k) }
	default:
		a, err := netip.ParseAddr(addr)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or a range", addr)
		}
		key := blockKey(a)
		match = func(k netip.Prefix) bool { return k == key }
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked()
	var out []Block
	for k, e := range b.m {
		if match(k) {
			out = append(out, e)
			delete(b.m, k)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s is not blocked", addr)
	}
	sortBlocks(out)
	for _, e := range out {
		b.log.Log(EventUnblocked, "", e.Addr, "", "block lifted by "+by+" (it was until "+e.Until.Format(time.RFC3339)+": "+e.Reason+")")
		if b.lifted != nil {
			b.lifted(e.Addr)
		}
	}
	b.saveLocked()
	return out, nil
}

// OnLifted sets what is told of each block lifted by Remove (the web
// interface frees the address's pause with it).
func (b *BlockList) OnLifted(f func(addr string)) {
	b.mu.Lock()
	b.lifted = f
	b.mu.Unlock()
}

// unmapBits is p's length once an IPv4 address written as IPv6 is IPv4.
func unmapBits(p netip.Prefix) int {
	if p.Addr().Is4In6() {
		if p.Bits() < 96 {
			return 0
		}
		return p.Bits() - 96
	}
	return p.Bits()
}

// List is the blocks in force now, ending soonest first.
func (b *BlockList) List() []Block {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pruneLocked()
	out := make([]Block, 0, len(b.m))
	for _, e := range b.m {
		out = append(out, e)
	}
	sortBlocks(out)
	return out
}

// Prune ends the blocks whose time is up (each goes to the access log).
func (b *BlockList) Prune() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.pruneLocked()
	b.mu.Unlock()
}

func (b *BlockList) pruneLocked() {
	now := b.now()
	var ended []Block
	for k, e := range b.m {
		if !e.Until.After(now) {
			ended = append(ended, e)
			delete(b.m, k)
		}
	}
	if len(ended) == 0 {
		return
	}
	sortBlocks(ended)
	for _, e := range ended {
		b.log.Log(EventUnblocked, "", e.Addr, "", "block ended (it was until "+e.Until.Format(time.RFC3339)+": "+e.Reason+")")
	}
	b.saveLocked()
}

func sortBlocks(l []Block) {
	sort.Slice(l, func(i, j int) bool {
		if !l[i].Until.Equal(l[j].Until) {
			return l[i].Until.Before(l[j].Until)
		}
		return l[i].Addr < l[j].Addr
	})
}

// saveLocked writes the blocks to the file (readable by the service's
// account only), replacing it in one step.
func (b *BlockList) saveLocked() {
	if b.path == "" {
		return
	}
	list := make([]Block, 0, len(b.m))
	for _, e := range b.m {
		list = append(list, e)
	}
	sortBlocks(list)
	data, err := json.MarshalIndent(list, "", "  ")
	if err == nil {
		err = writePrivate(b.path, data)
	}
	if err != nil && b.debug != nil {
		b.debug("Web interface: the blocked addresses cannot be saved: " + err.Error())
	}
}
