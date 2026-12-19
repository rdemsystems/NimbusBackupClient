package api

// Who may reach the web interface over the network (WebSettings.Allow):
// the range maths, how a range is shown, the warnings when access is
// widened, the computer's network cards, and the check of each request's
// address (AllowMatcher).

import (
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// WebAllow is who may reach the web interface when it is on the network
// (WebSettings.Network). This computer (its loopback and its own addresses)
// always may. Nothing set: the same network (each card's own range), the
// default once network access is on. Not on the network at all, only this
// computer (EffectiveAllow).
type WebAllow struct {
	// SameNetworkOff leaves out the same network: the range each network
	// card of the computer is set to, as it is set now (read again as cards
	// change), less CardsOff. On unless this is set.
	SameNetworkOff bool `json:"same_network_off,omitempty"`
	// CardsOff are the card ranges left out: a card's name (all its ranges)
	// or one range as the card shows it (192.168.0.0/24).
	CardsOff []string `json:"cards_off,omitempty"`
	// CardsOn are the internal cards (container and virtual machine
	// networks, Tailscale: NetworkCard.Kind) taken in, named the same way.
	// They are left out unless listed here.
	CardsOn []string `json:"cards_on,omitempty"`
	// Ranges are more ranges (CIDR) and single addresses, on top.
	Ranges []string `json:"ranges,omitempty"`
	// Any: every address (not recommended).
	Any bool `json:"any,omitempty"`
}

// TailscaleRanges are the addresses Tailscale gives its computers.
var TailscaleRanges = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}

// MaxAllowEntries is how many ranges, and how many cards left out, at most.
const MaxAllowEntries = 64

// ParseAllowEntry reads a range (CIDR) or a single address. A range's
// address is cut to its first (192.168.0.7/24 is 192.168.0.0/24); an IPv4
// address written as IPv6 (::ffff:192.168.0.7) is IPv4.
func ParseAllowEntry(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return netip.Prefix{}, errors.New("an empty address")
	}
	if strings.Contains(s, "%") {
		return netip.Prefix{}, fmt.Errorf("%q: an address with a zone (%%) cannot be listed", s)
	}
	if strings.Contains(s, "/") {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return netip.Prefix{}, fmt.Errorf("%q is not a range such as 192.168.1.0/24 or fd00::/64", s)
		}
		a, bits := p.Addr(), p.Bits()
		if a.Is4In6() {
			if bits < 96 {
				return netip.Prefix{}, fmt.Errorf("%q is not a range such as 192.168.1.0/24", s)
			}
			a, bits = a.Unmap(), bits-96
		}
		return netip.PrefixFrom(a, bits).Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not an address or a range such as 192.168.1.0/24", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// AllowEntryString is how a range is kept: CIDR, a single address without
// its /32 or /128.
func AllowEntryString(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// ParseAllowList splits a list of entries given as one string: commas,
// semicolons or new lines between, not spaces, as a card's name can hold
// them ("Ethernet 2" on Windows).
func ParseAllowList(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Validate checks the ranges and the cards left out.
func (a WebAllow) Validate() error {
	if len(a.Ranges) > MaxAllowEntries || len(a.CardsOff) > MaxAllowEntries || len(a.CardsOn) > MaxAllowEntries {
		return fmt.Errorf("web interface: at most %d addresses or ranges, and %d cards left out or taken in", MaxAllowEntries, MaxAllowEntries)
	}
	for _, r := range a.Ranges {
		if _, err := ParseAllowEntry(r); err != nil {
			return fmt.Errorf("web interface: %w", err)
		}
	}
	for _, c := range append(append([]string(nil), a.CardsOff...), a.CardsOn...) {
		if c == "" || len(c) > 128 || strings.ContainsAny(c, "\r\n\t") {
			return fmt.Errorf("web interface: %q is not a card's name or range", c)
		}
	}
	return nil
}

// normalCards is a list of card names and ranges without repeats, each
// range in the form it is kept.
func normalCards(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range in {
		c = strings.TrimSpace(c)
		if p, err := ParseAllowEntry(c); err == nil && strings.Contains(c, "/") {
			c = p.String()
		}
		if k := strings.ToLower(c); c != "" && !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}

// Normalized has each range in the form it is kept, without repeats, and
// the cards left out without repeats.
func (a WebAllow) Normalized() (WebAllow, error) {
	if err := a.Validate(); err != nil {
		return a, err
	}
	out := WebAllow{SameNetworkOff: a.SameNetworkOff, Any: a.Any}
	seen := map[string]bool{}
	for _, r := range a.Ranges {
		p, _ := ParseAllowEntry(r)
		s := AllowEntryString(p)
		if !seen[s] {
			seen[s] = true
			out.Ranges = append(out.Ranges, s)
		}
	}
	out.CardsOff = normalCards(a.CardsOff)
	out.CardsOn = normalCards(a.CardsOn)
	return out, nil
}

// lastAddr is the last address of p.
func lastAddr(p netip.Prefix) netip.Addr {
	p = p.Masked()
	b := p.Addr().AsSlice()
	bits := p.Bits()
	for i := range b {
		lo := i * 8
		switch {
		case bits <= lo:
			b[i] = 0xff
		case bits < lo+8:
			b[i] |= byte(0xff >> uint(bits-lo))
		}
	}
	a, _ := netip.AddrFromSlice(b)
	return a
}

// FirstLast is a range's first and last address.
func FirstLast(p netip.Prefix) (netip.Addr, netip.Addr) {
	p = p.Masked()
	return p.Addr(), lastAddr(p)
}

// RangeSize says how many addresses p holds: exactly for IPv4 (and small
// IPv6 ranges), "about ..." in words for the rest.
func RangeSize(p netip.Prefix) string {
	host := p.Addr().BitLen() - p.Bits()
	if host <= 32 {
		n := uint64(1) << uint(host)
		if n == 1 {
			return "1 address"
		}
		return groupDigits(n) + " addresses"
	}
	return "about " + aboutPowerOfTwo(host) + " addresses"
}

// aboutPowerOfTwo is 2 to the power k in words: 18 billion billion for 64.
func aboutPowerOfTwo(k int) string {
	v := math.Ldexp(1, k)
	exp := int(math.Floor(math.Log10(v)/3)) * 3
	m := v / math.Pow(10, float64(exp))
	var num string
	if m >= 10 {
		num = strconv.FormatFloat(math.Round(m), 'f', 0, 64)
	} else {
		num = strings.TrimSuffix(strconv.FormatFloat(math.Round(m*10)/10, 'f', 1, 64), ".0")
	}
	var words []string
	switch exp % 9 {
	case 3:
		words = append(words, "thousand")
	case 6:
		words = append(words, "million")
	}
	for i := 0; i < exp/9; i++ {
		words = append(words, "billion")
	}
	if len(words) == 0 {
		return num
	}
	return num + " " + strings.Join(words, " ")
}

// groupDigits writes n with commas: 65,536.
func groupDigits(n uint64) string {
	s := strconv.FormatUint(n, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// DescribeRange is how a range is shown: "192.168.0.0/16: 192.168.0.0 to
// 192.168.255.255 (65,536 addresses)", "192.168.0.50 (1 address)", and for
// IPv6 "fd00::/64: fd00:: to fd00::ffff:ffff:ffff:ffff (a /64: about 18
// billion billion addresses)".
func DescribeRange(p netip.Prefix) string {
	p = p.Masked()
	if p.IsSingleIP() {
		return p.Addr().String() + " (1 address)"
	}
	first, last := FirstLast(p)
	size := RangeSize(p)
	if p.Addr().Is6() {
		size = "a /" + strconv.Itoa(p.Bits()) + ": " + size
	}
	return fmt.Sprintf("%s: %s to %s (%s)", p, first, last, size)
}

// DescribeAny is how "every address" is shown.
const DescribeAny = "Every address (not recommended)"

// privateRanges are the ranges not reached from the internet: private IPv4,
// the carrier-grade NAT range (Tailscale's too), IPv6 unique local, and
// loopback and link-local.
var privateRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "fc00::/7", "::1/128", "fe80::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// IsPublicRange reports whether p holds any address of the internet: it is
// not wholly within a private, carrier-grade NAT or unique local range.
func IsPublicRange(p netip.Prefix) bool {
	p = p.Masked()
	for _, r := range privateRanges {
		if r.Addr().Is4() == p.Addr().Is4() && r.Bits() <= p.Bits() && r.Contains(p.Addr()) {
			return false
		}
	}
	return true
}

// The warnings when access is widened.
const (
	allowOutside = "To reach the web interface from outside, use WireGuard or Tailscale rather than port forwarding or a DMZ."
)

// allowWarning is what is said when a range (shown as shown) is added: a
// public range is not recommended.
func allowWarning(shown string, public bool) string {
	if public {
		return "Not recommended: " + shown + " is a public range, so computers on the internet in it could reach the sign-in page. " + allowOutside
	}
	return "Computers in " + shown + " can now reach the sign-in page."
}

// NetworkCard is one range of one of the computer's network cards.
type NetworkCard struct {
	Name  string       `json:"name"`
	Range netip.Prefix `json:"range"`
	// Kind is empty for a card on a real network (a LAN card, a LAN bridge
	// or bond), else CardContainer, CardVM, CardVPN or CardTailscale
	// (CardKind).
	Kind string `json:"kind,omitempty"`
}

// Internal reports whether the card is a container or virtual machine
// network, a tunnel or VPN, or Tailscale: not part of the same network
// unless taken in.
func (c NetworkCard) Internal() bool { return c.Kind != "" }

// The widest card range that is part of the same network by default.
const (
	minCardBits4 = 8
	minCardBits6 = 32
	// onLinkBits6 is the longest IPv6 prefix a global range can have and
	// still be a network's own on-link prefix (SLAAC uses /64).
	onLinkBits6 = 64
)

// CardPublic reports whether the card's range is public in the sense of
// the warnings: IsPublicRange, except a real card's global IPv6 prefix of
// /64 or longer, which is its own network's on-link prefix (only the
// computers on that network have those addresses).
func (c NetworkCard) CardPublic() bool {
	r := c.Range.Masked()
	if !IsPublicRange(r) {
		return false
	}
	return !(r.Addr().Is6() && !c.Internal() && r.Bits() >= onLinkBits6)
}

// Wide reports whether the card's range is wider than /8 (IPv4) or /32
// (IPv6).
func (c NetworkCard) Wide() bool {
	if c.Range.Addr().Is4() {
		return c.Range.Bits() < minCardBits4
	}
	return c.Range.Bits() < minCardBits6
}

// DefaultOff says why a card range is not part of the same network unless
// taken in (WebAllow.CardsOn), "" when it is: an internal card, a public
// range, a very wide one.
func (c NetworkCard) DefaultOff() string {
	switch {
	case c.Internal():
		return "internal"
	case c.Wide():
		return "wide"
	case c.CardPublic():
		return "public"
	}
	return ""
}

// Label is the card's name with its kind: "docker0 (container network)".
func (c NetworkCard) Label() string {
	if l := cardKindLabel[c.Kind]; l != "" {
		return c.Name + " (" + l + ")"
	}
	return c.Name
}

// SystemNetwork reads the computer's network cards that are up: each
// card's own ranges (not loopback, not link-local, IPv4 and IPv6), and
// every address of the computer (its own, loopback and link-local too).
func SystemNetwork() (cards []NetworkCard, own []netip.Addr) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, nil
	}
	seen := map[string]bool{}
	marks := readCardMarks()
	desc := cardDescriptions()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			own = append(own, ip)
			if ifc.Flags&net.FlagLoopback != 0 || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			p, ok := cardPrefix(ip, ipn.Mask)
			if !ok {
				continue
			}
			key := ifc.Name + " " + p.String()
			if !seen[key] {
				seen[key] = true
				kind := CardKind(ifc.Name, p, marks)
				if kind == "" {
					kind = cardKindFromDescription(desc[ifc.Index])
				}
				cards = append(cards, NetworkCard{Name: ifc.Name, Range: p, Kind: kind})
			}
		}
	}
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Name != cards[j].Name {
			return cards[i].Name < cards[j].Name
		}
		return cards[i].Range.Addr().Is4() && !cards[j].Range.Addr().Is4()
	})
	return cards, own
}

// cardPrefix is the range of a card's address with its mask. A mask that
// is not a run of ones, or of no bits at all, gives none: a card never
// becomes 0.0.0.0/0 or ::/0.
func cardPrefix(ip netip.Addr, mask net.IPMask) (netip.Prefix, bool) {
	ones, bits := mask.Size()
	if bits == 0 {
		return netip.Prefix{}, false
	}
	if ip.Is4() && bits == 128 {
		if ones < 96 {
			return netip.Prefix{}, false
		}
		ones -= 96
		bits = 32
	}
	if bits != ip.BitLen() || ones <= 0 {
		return netip.Prefix{}, false
	}
	p := netip.PrefixFrom(ip, ones).Masked()
	return p, p.IsValid()
}

// SameNetwork reports whether the cards' own ranges are allowed (the
// default).
func (a WebAllow) SameNetwork() bool { return !a.SameNetworkOff }

// LocalOnly is this computer only: no card ranges, nothing listed.
var LocalOnly = WebAllow{SameNetworkOff: true}

// EffectiveAllow is who may reach the web interface with w: its allow list
// on the network, this computer only when it is not on the network.
func EffectiveAllow(w WebSettings) WebAllow {
	if !w.Network {
		return LocalOnly
	}
	return w.Allow
}

// CardOn reports whether a card range is allowed: same network is on,
// neither the card's name nor this range is left out, and a range off by
// default (DefaultOff: internal, public or very wide) is taken in
// (CardsOn).
func (a WebAllow) CardOn(c NetworkCard) bool {
	if !a.SameNetwork() || cardListed(a.CardsOff, c) {
		return false
	}
	if c.DefaultOff() != "" {
		return cardListed(a.CardsOn, c)
	}
	return true
}

// cardListed reports whether the card's name or this range is in list.
func cardListed(list []string, c NetworkCard) bool {
	for _, e := range list {
		e = strings.TrimSpace(e)
		if strings.EqualFold(e, c.Name) {
			return true
		}
		if p, err := ParseAllowEntry(e); err == nil && strings.Contains(e, "/") && p == c.Range.Masked() {
			return true
		}
	}
	return false
}

// AllowCardView is one card range as the settings show it.
type AllowCardView struct {
	Name  string `json:"name"`
	Range string `json:"range"`
	// Kind and Label as NetworkCard has them.
	Kind    string `json:"kind,omitempty"`
	Label   string `json:"label"`
	Display string `json:"display"`
	On      bool   `json:"on"`
	// Public as NetworkCard.CardPublic, Wide as NetworkCard.Wide.
	Public bool `json:"public,omitempty"`
	Wide   bool `json:"wide,omitempty"`
	// DefaultOff as NetworkCard.DefaultOff (internal, public, wide): off
	// unless ticked; Note says why in words.
	DefaultOff string `json:"default_off,omitempty"`
	Note       string `json:"note,omitempty"`
}

// cardOffNote is why a card range is off by default, in words.
var cardOffNote = map[string]string{
	"internal": "not part of the same network unless ticked",
	"public":   "a public range: not part of the same network unless ticked (not recommended)",
	"wide":     "a very wide range: not part of the same network unless ticked (not recommended)",
}

// AllowRangeView is one listed range or address as the settings show it.
type AllowRangeView struct {
	Entry   string `json:"entry"`
	Display string `json:"display"`
	Public  bool   `json:"public,omitempty"`
}

// AllowView is the allow list as the settings and salvanza-cli webui status
// show it.
type AllowView struct {
	Any         bool             `json:"any,omitempty"`
	SameNetwork bool             `json:"same_network,omitempty"`
	Cards       []AllowCardView  `json:"cards,omitempty"`
	Ranges      []AllowRangeView `json:"ranges,omitempty"`
	// Lines is all of it in words, one line each, as status shows it.
	Lines []string `json:"lines"`
}

// DescribeAllow shows a as it applies with these cards.
func DescribeAllow(a WebAllow, cards []NetworkCard) AllowView {
	v := AllowView{Any: a.Any, SameNetwork: a.SameNetwork()}
	v.Lines = append(v.Lines, "This computer (always)")
	if a.Any {
		v.Lines = append(v.Lines, DescribeAny)
	}
	for _, c := range cards {
		off := c.DefaultOff()
		cv := AllowCardView{Name: c.Name, Range: c.Range.String(), Kind: c.Kind, Label: c.Label(), Display: DescribeRange(c.Range), On: a.CardOn(c),
			Public: c.CardPublic(), Wide: c.Wide(), DefaultOff: off, Note: cardOffNote[off]}
		v.Cards = append(v.Cards, cv)
		if cv.On {
			v.Lines = append(v.Lines, "Same network, "+cv.Label+": "+cv.Display+publicMark(cv.Public)+wideMark(cv.Wide))
		}
	}
	lan := 0
	for _, c := range cards {
		if c.DefaultOff() == "" {
			lan++
		}
	}
	if a.SameNetwork() && lan == 0 {
		v.Lines = append(v.Lines, "Same network: no network card has an address now")
	}
	for _, r := range a.Ranges {
		p, err := ParseAllowEntry(r)
		if err != nil {
			continue
		}
		rv := AllowRangeView{Entry: AllowEntryString(p), Display: DescribeRange(p), Public: IsPublicRange(p)}
		v.Ranges = append(v.Ranges, rv)
		v.Lines = append(v.Lines, rv.Display+publicMark(rv.Public))
	}
	return v
}

func publicMark(public bool) string {
	if public {
		return " [public range: not recommended]"
	}
	return ""
}

func wideMark(wide bool) string {
	if wide {
		return " [very wide range: not recommended]"
	}
	return ""
}

// AllowWidening is what to warn of when the allow list goes from old to
// next with these cards: every address or range that can reach the page
// now and could not before, the strongest for every address and for
// public ranges. Nothing when access is only narrowed.
func AllowWidening(old, next WebAllow, cards []NetworkCard) []string {
	if old.Any {
		return nil
	}
	var out []string
	if next.Any {
		out = append(out, "Not recommended: every address may now reach the sign-in page, from any network the computer is on. "+allowOutside)
		return out
	}
	covered := func(p netip.Prefix) bool {
		for _, c := range cards {
			if old.CardOn(c) && c.Range.Bits() <= p.Bits() && c.Range.Contains(p.Addr()) {
				return true
			}
		}
		for _, r := range old.Ranges {
			if q, err := ParseAllowEntry(r); err == nil && q.Addr().Is4() == p.Addr().Is4() && q.Bits() <= p.Bits() && q.Contains(p.Addr()) {
				return true
			}
		}
		return false
	}
	for _, c := range cards {
		if next.CardOn(c) && !covered(c.Range) {
			shown := DescribeRange(c.Range) + " (same network, " + c.Label() + ")"
			if c.Wide() {
				out = append(out, "Not recommended: "+shown+" is a very wide range, so a great many computers could reach the sign-in page. "+allowOutside)
				continue
			}
			out = append(out, allowWarning(shown, c.CardPublic()))
		}
	}
	for _, r := range next.Ranges {
		p, err := ParseAllowEntry(r)
		if err != nil || covered(p) {
			continue
		}
		out = append(out, allowWarning(DescribeRange(p), IsPublicRange(p)))
	}
	return out
}

// AllowMatcher checks each request's address against the allow list. The
// cards are read again every CardsEvery, and at once (at most every
// CardsRetry) when an address is refused, so a range follows its card when
// the card changes.
//
// This computer may always reach it, except in an application container
// on the network: there a port forwarder (rootless Docker or Podman, a
// proxy in the container) can make any client seem to come from loopback
// or the container's own address, so loopback counts only when listed (or
// every address is allowed) and the container's own addresses only as any
// other address does. The gateway of a container's own network
// (BridgeGateway), which Docker's proxy hands every client over from, is
// likewise refused unless a listed range or every address covers it.
type AllowMatcher struct {
	allow  WebAllow
	ranges []netip.Prefix
	// Container: the service runs in an application container
	// (ApplicationContainer), for BridgeGateway. Network: it listens on
	// the network, not on loopback only.
	container, network bool
	// logf, when set, is told when the same network's ranges change.
	logf func(string)

	mu       sync.Mutex
	read     func() ([]NetworkCard, []netip.Addr)
	now      func() time.Time
	readAt   time.Time
	cards    []NetworkCard
	own      map[netip.Addr]bool
	cardsTry time.Time
	onRanges string
}

// How often the cards are read again.
const (
	CardsEvery = 30 * time.Second
	CardsRetry = 5 * time.Second
)

// NewAllowMatcher is the check for a; container says the service runs in
// an application container, network that it listens on the network.
func NewAllowMatcher(a WebAllow, container, network bool) *AllowMatcher {
	return newAllowMatcher(a, container, network, SystemNetwork, time.Now)
}

// NewAllowMatcherFrom is NewAllowMatcher with the cards and this computer's
// own addresses from read, and the time from now: for tests, here and in
// the web server's, which check requests through the real matcher.
func NewAllowMatcherFrom(a WebAllow, container, network bool, read func() ([]NetworkCard, []netip.Addr), now func() time.Time) *AllowMatcher {
	return newAllowMatcher(a, container, network, read, now)
}

func newAllowMatcher(a WebAllow, container, network bool, read func() ([]NetworkCard, []netip.Addr), now func() time.Time) *AllowMatcher {
	m := &AllowMatcher{allow: a, container: container, network: network, read: read, now: now}
	for _, r := range a.Ranges {
		if p, err := ParseAllowEntry(r); err == nil {
			m.ranges = append(m.ranges, p)
		}
	}
	return m
}

// SetLog sets where a change of the same network's ranges is told (once
// per change, after the first reading).
func (m *AllowMatcher) SetLog(logf func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logf = logf
}

// refreshLocked reads the cards again.
func (m *AllowMatcher) refreshLocked() {
	first := m.readAt.IsZero()
	cards, own := m.read()
	m.cards = cards
	m.own = make(map[netip.Addr]bool, len(own))
	for _, a := range own {
		m.own[a.Unmap().WithZone("")] = true
	}
	m.readAt = m.now()
	var on []string
	for _, c := range cards {
		if m.allow.CardOn(c) {
			on = append(on, c.Name+" "+c.Range.String())
		}
	}
	sig := strings.Join(on, ", ")
	if !first && sig != m.onRanges && m.logf != nil {
		if sig == "" {
			m.logf("Web interface: the network cards changed; the same network now has no ranges")
		} else {
			m.logf("Web interface: the network cards changed; the same network is now " + sig)
		}
	}
	m.onRanges = sig
}

// trustsLocal reports whether loopback and this computer's own addresses
// are allowed without being listed: always, except in an application
// container that listens on the network.
func (m *AllowMatcher) trustsLocal() bool { return !(m.container && m.network) }

// Cards is the card ranges as last read (read now when never read or old).
func (m *AllowMatcher) Cards() []NetworkCard {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readAt.IsZero() || m.now().Sub(m.readAt) >= CardsEvery {
		m.refreshLocked()
	}
	return append([]NetworkCard(nil), m.cards...)
}

// Allowed reports whether a request from ip may go on.
func (m *AllowMatcher) Allowed(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() {
		return false
	}
	// Every address, and what is listed, cover everything.
	if m.allow.Any {
		return true
	}
	for _, p := range m.ranges {
		if p.Contains(ip) {
			return true
		}
	}
	if ip.IsLoopback() {
		return m.trustsLocal()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if m.readAt.IsZero() || now.Sub(m.readAt) >= CardsEvery {
		m.refreshLocked()
	}
	if m.matchCardsLocked(ip) {
		return true
	}
	// Refused: perhaps a card has changed since it was read.
	if now.Sub(m.readAt) >= CardsRetry && now.Sub(m.cardsTry) >= CardsRetry {
		m.cardsTry = now
		m.refreshLocked()
		return m.matchCardsLocked(ip)
	}
	return false
}

// Own reports whether ip is loopback or one of this computer's own
// addresses (as last read): those are never blocked automatically.
func (m *AllowMatcher) Own(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if ip.IsLoopback() {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readAt.IsZero() || m.now().Sub(m.readAt) >= CardsEvery {
		m.refreshLocked()
	}
	return m.own[ip]
}

func (m *AllowMatcher) matchCardsLocked(ip netip.Addr) bool {
	// This computer's own addresses; in an application container on the
	// network they count only as any other address does (the same network
	// or listed), as a forwarder in the container can use them.
	if m.own[ip] && m.trustsLocal() {
		return true
	}
	// The container network's gateway only when listed (checked before).
	if m.gatewayLocked(ip) {
		return false
	}
	for _, c := range m.cards {
		if m.allow.CardOn(c) && c.Range.Contains(ip) {
			return true
		}
	}
	return false
}

// containerPools are the ranges Docker (172.17.0.0/16 to 172.31.0.0/16)
// and Podman (10.88.0.0/16) give their networks by default.
var containerPools = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("10.88.0.0/16")}

// BridgeGateway reports whether ip is, in a container, the gateway of the
// container's own network (its range's first address, in Docker's or
// Podman's own ranges: 172.17.0.1 on Docker's bridge), which every client
// seems to come from when the container's network hides their addresses
// (NAT, or Docker's own proxy).
func (m *AllowMatcher) BridgeGateway(ip netip.Addr) bool {
	if !m.container {
		return false
	}
	ip = ip.Unmap().WithZone("")
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readAt.IsZero() {
		m.refreshLocked()
	}
	return m.gatewayLocked(ip)
}

func (m *AllowMatcher) gatewayLocked(ip netip.Addr) bool {
	if !m.container || !ip.Is4() || m.own[ip] {
		return false
	}
	pool := false
	for _, p := range containerPools {
		if p.Contains(ip) {
			pool = true
		}
	}
	if !pool {
		return false
	}
	for _, c := range m.cards {
		if c.Range.Addr().Is4() && c.Range.Bits() < 31 && c.Range.Masked().Addr().Next() == ip {
			return true
		}
	}
	return false
}

// Gateways are, in an application container, the gateways of its own
// networks (BridgeGateway), for the status.
func (m *AllowMatcher) Gateways() []netip.Addr {
	if !m.container {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readAt.IsZero() {
		m.refreshLocked()
	}
	var out []netip.Addr
	for _, c := range m.cards {
		if !c.Range.Addr().Is4() || c.Range.Bits() >= 31 {
			continue
		}
		if g := c.Range.Masked().Addr().Next(); m.gatewayLocked(g) {
			out = append(out, g)
		}
	}
	return out
}

// ContainerAllowNote is what the status says in an application container
// on the network: loopback counts only when listed, and the gateways of the
// container's networks are refused unless listed.
func ContainerAllowNote(gateways []netip.Addr) string {
	note := "In this container, loopback (127.0.0.1, ::1) counts only when listed: a port forwarder can make any client look local."
	if len(gateways) == 0 {
		return note
	}
	var s []string
	for _, g := range gateways {
		s = append(s, g.String())
	}
	return note + " Requests from " + strings.Join(s, ", ") + ", the gateway of the container's network, are refused unless a listed address or range, or every address, covers them: " +
		"Docker's proxy hands clients over from there (IPv6 clients, the computer itself through a published port, Docker Desktop), which hides who they are. Use host networking (network_mode: host) so the real addresses arrive."
}
