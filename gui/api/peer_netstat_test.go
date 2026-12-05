package api

import (
	"net/netip"
	"testing"
)

// The heading and rows as macOS 15 prints them (netstat -anv -p tcp).
const netstatSample = `Active Internet connections (including servers)
Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)          rxbytes      txbytes  rhiwat  shiwat    pid   epid state  options           gencnt    flags   flags1 usecnt rtncnt fltrs
tcp4       0      0  127.0.0.1.18765        127.0.0.1.50123        ESTABLISHED         9182         4065  131072  131768    412      0 00182 0000000c 0000000000000fa8 00000080 01000900      2      0 000000
tcp4       0      0  127.0.0.1.50123        127.0.0.1.18765        ESTABLISHED          100          200  131072  131768    977      0 00182 0000000c 0000000000000fa9 00000080 01000900      2      0 000000
tcp4       0      0  127.0.0.1.18765        *.*                    LISTEN                 0            0  131072  131072    412      0 00180 00000006 000000000000007e 00000000 00000900      1      0 000000
tcp6       0      0  *.22                   *.*                    LISTEN                 0            0  131072  131072      1      0 00180 00000006 000000000000007d 00000000 00000800      1      0 000000
tcp6       0      0  fe80::1%lo0.49152      fe80::1%lo0.18765      TIME_WAIT              0            0  131072  131072      0      0 00180 00000006 000000000000007d 00000000 00000800      1      0 000000
`

func TestParseNetstatDarwin(t *testing.T) {
	rows, err := parseNetstatDarwin(netstatSample)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5", len(rows))
	}
	r := rows[0]
	if r.PID != 412 || r.Listening || r.Local != netip.MustParseAddrPort("127.0.0.1:18765") || r.Remote != netip.MustParseAddrPort("127.0.0.1:50123") {
		t.Errorf("row 0 = %+v", r)
	}
	if !rows[2].Listening || rows[2].PID != 412 || rows[2].Local.Port() != 18765 || rows[2].Remote.Port() != 0 {
		t.Errorf("row 2 = %+v", rows[2])
	}
	if rows[3].Local.Addr() != netip.IPv6Unspecified() || rows[3].PID != 1 {
		t.Errorf("row 3 = %+v", rows[3])
	}
	if !rows[4].TimeWait || rows[4].Local != netip.MustParseAddrPort("[fe80::1]:49152") {
		t.Errorf("row 4 = %+v", rows[4])
	}
}

// A second reading must show the sockets the verdict used, with the same
// processes; other connections to the service may come and go.
func TestSameHolders(t *testing.T) {
	before, err := parseNetstatDarwin(netstatSample)
	if err != nil {
		t.Fatal(err)
	}
	end := before[0].TCPRow
	if err := sameHolders(before, before, end); err != nil {
		t.Fatalf("same table: %v", err)
	}
	change := func(f func([]netstatRow) []netstatRow) []netstatRow {
		return f(append([]netstatRow(nil), before...))
	}
	// The listener now held by another process (its pid reused or passed on).
	if err := sameHolders(before, change(func(r []netstatRow) []netstatRow { r[2].PID = 413; return r }), end); err != errHoldersChanged {
		t.Errorf("listener changed hands: %v", err)
	}
	// The listener gone.
	if err := sameHolders(before, change(func(r []netstatRow) []netstatRow { return append(r[:2:2], r[3:]...) }), end); err != errHoldersChanged {
		t.Errorf("listener gone: %v", err)
	}
	// The connection's own end gone.
	if err := sameHolders(before, change(func(r []netstatRow) []netstatRow { return r[1:] }), end); err != errHoldersChanged {
		t.Errorf("connection gone: %v", err)
	}
	// Another connection to the service closed in between: no matter.
	other := append(change(func(r []netstatRow) []netstatRow { return r }), netstatRow{
		TCPRow: TCPRow{Local: netip.MustParseAddrPort("127.0.0.1:18765"), Remote: netip.MustParseAddrPort("127.0.0.1:50999")}, PID: 412})
	if err := sameHolders(other, before, end); err != nil {
		t.Errorf("another connection closed: %v", err)
	}
	// A connection not yet accepted (pid 0) that is accepted by the second
	// reading proves nothing either way.
	waiting := change(func(r []netstatRow) []netstatRow { r[0].PID = 0; return r })
	if err := sameHolders(waiting, before, end); err != nil {
		t.Errorf("accepted in between: %v", err)
	}
}

func TestParseNetstatDarwinNoHeading(t *testing.T) {
	if _, err := parseNetstatDarwin("tcp4 0 0 127.0.0.1.1 127.0.0.1.2 ESTABLISHED 1 2 3 4 5\n"); err == nil {
		t.Fatal("a row without the heading must be refused")
	}
}
