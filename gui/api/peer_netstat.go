package api

import (
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// macOS: "netstat -anv -p tcp" lists every TCP socket with the process that
// holds it (the pid column), for any user, with no cgo:
//
//	Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)  rxbytes txbytes rhiwat shiwat  pid  epid ...
//	tcp4       0      0  127.0.0.1.18765        127.0.0.1.50123        ESTABLISHED  ...                         412     0 ...
//	tcp46      0      0  *.18765                *.*                    LISTEN       ...
//
// An address is the IP, a dot and the port ("*" for any address). The
// parser is here, not in peer_darwin.go, so that its tests run everywhere.

// netstatRow is one socket of netstat -anv, with the pid that holds it.
type netstatRow struct {
	TCPRow
	PID int
}

// parseNetstatDarwin reads the TCP rows of netstat -anv -p tcp. Owner is left
// 0: the caller fills it from the pid.
func parseNetstatDarwin(text string) ([]netstatRow, error) {
	var rows []netstatRow
	pidCol := -1
	for i, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "Proto" {
			// The heading names the columns. "Local Address" and "Foreign
			// Address" are two words each there and one field in a row.
			for j, h := range f {
				if h == "pid" {
					pidCol = j - 2
				}
			}
			continue
		}
		if !strings.HasPrefix(f[0], "tcp") {
			continue
		}
		if pidCol < 0 || len(f) <= pidCol {
			return nil, fmt.Errorf("line %d: no pid column in netstat's output", i+1)
		}
		local, err := parseNetstatAddr(f[3])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		remote, err := parseNetstatAddr(f[4])
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		pid, err := strconv.Atoi(f[pidCol])
		if err != nil {
			return nil, fmt.Errorf("line %d: pid %q: %w", i+1, f[pidCol], err)
		}
		rows = append(rows, netstatRow{
			TCPRow: TCPRow{Local: local, Remote: remote, Listening: f[5] == "LISTEN", TimeWait: f[5] == "TIME_WAIT"},
			PID:    pid,
		})
	}
	return rows, nil
}

// errHoldersChanged: a socket the verdict rested on closed or passed to
// another process while its user was looked up.
var errHoldersChanged = fmt.Errorf("the sockets on the service's port changed while they were checked")

// sameHolders checks a second reading of the table (after) against the one
// the verdict used (before): every socket the verdict rested on, the
// service's end of the connection (end) and each socket listening on its
// port, is still there and held by the same process. Without it, a process
// that exited between netstat and ps could leave its pid to a root process.
// A row with no process yet (pid 0, not accepted) proves nothing and is
// skipped.
func sameHolders(before, after []netstatRow, end TCPRow) error {
	port := end.Local.Port()
	type sock struct {
		local, remote netip.AddrPort
		listening     bool
	}
	now := make(map[sock]int, len(after))
	for _, r := range after {
		if r.Local.Port() == port && !r.TimeWait {
			now[sock{unmapped(r.Local), unmapped(r.Remote), r.Listening}] = r.PID
		}
	}
	for _, r := range before {
		if r.PID <= 0 || r.Local.Port() != port || r.TimeWait {
			continue
		}
		isEnd := !r.Listening && unmapped(r.Local) == unmapped(end.Local) && unmapped(r.Remote) == unmapped(end.Remote)
		if !r.Listening && !isEnd {
			continue // another connection to the service: not part of the verdict
		}
		if pid, ok := now[sock{unmapped(r.Local), unmapped(r.Remote), r.Listening}]; !ok || pid != r.PID {
			return errHoldersChanged
		}
	}
	return nil
}

// parseNetstatAddr reads "127.0.0.1.18765", "::1.18765", "*.18765" or "*.*"
// ("*" is the any address; a "*" port is 0).
func parseNetstatAddr(s string) (netip.AddrPort, error) {
	dot := strings.LastIndexByte(s, '.')
	if dot < 0 {
		return netip.AddrPort{}, fmt.Errorf("address %q", s)
	}
	host, port := s[:dot], s[dot+1:]
	var p uint64
	if port != "*" {
		var err error
		if p, err = strconv.ParseUint(port, 10, 16); err != nil {
			return netip.AddrPort{}, fmt.Errorf("address %q: port: %w", s, err)
		}
	}
	addr := netip.IPv6Unspecified()
	if host != "*" {
		// A link-local IPv6 address carries its zone after %.
		if i := strings.IndexByte(host, '%'); i >= 0 {
			host = host[:i]
		}
		a, err := netip.ParseAddr(host)
		if err != nil {
			return netip.AddrPort{}, fmt.Errorf("address %q: %w", s, err)
		}
		addr = a
	}
	return netip.AddrPortFrom(addr, uint16(p)), nil // #nosec G115 -- ParseUint above bounds it to 16 bits
}
