//go:build darwin

package api

import (
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
)

// defaultServicePeerCheck accepts conn when root owns its other end and every
// socket listening on the port (checkRootService), as on Linux. The service
// runs as root under launchd. macOS lists the sockets with the process that
// holds each (netstat -anv, peer_netstat.go); ps gives that process's user.
func defaultServicePeerCheck(conn net.Conn) error {
	addr := conn.RemoteAddr().String()
	srv, err := addrPortOf(conn.RemoteAddr())
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	end, table, err := serviceEnd(conn, func() ([]TCPRow, error) { return readNetstatTCP(srv.Port()) })
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	return checkRootService(addr, end, table)
}

// unknownOwner stands for a process whose user could not be found: never
// root, so a socket of unknown owner is refused.
const unknownOwner = ^uint32(0) - 1

// readNetstatTCP reads the TCP table and fills in the owner of the sockets
// on port (the only ones the verdict looks at). A socket no process holds yet
// (pid 0: a connection still waiting to be accepted) is left as 0, and the
// verdict then goes by the listening sockets, as on Linux.
func readNetstatTCP(port uint16) ([]TCPRow, error) {
	out, err := exec.Command("/usr/sbin/netstat", "-anv", "-p", "tcp").Output() // #nosec G204 -- fixed arguments
	if err != nil {
		return nil, fmt.Errorf("netstat: %w", err)
	}
	rows, err := parseNetstatDarwin(string(out))
	if err != nil {
		return nil, err
	}
	uids := map[int]uint32{}
	table := make([]TCPRow, 0, len(rows))
	for _, r := range rows {
		if r.Local.Port() == port && r.PID > 0 {
			uid, ok := uids[r.PID]
			if !ok {
				uid = processUID(r.PID)
				uids[r.PID] = uid
			}
			r.Owner = uid
		}
		table = append(table, r.TCPRow)
	}
	return table, nil
}

// processUID is the user a process runs as, from ps (any user may ask).
func processUID(pid int) uint32 {
	out, err := exec.Command("/bin/ps", "-o", "uid=", "-p", strconv.Itoa(pid)).Output() // #nosec G204 -- a pid netstat listed
	if err != nil {
		return unknownOwner
	}
	uid, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 32)
	if err != nil {
		return unknownOwner
	}
	return uint32(uid) // #nosec G115 -- ParseUint above bounds it to 32 bits
}
