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
//
// Why this is trusted, and why it is not done another way:
//
//   - macOS has no per-socket owner in a file as Linux has (/proc/net/tcp).
//     LOCAL_PEERPID and LOCAL_PEERCRED answer only for Unix domain sockets,
//     not for this TCP connection, and finding the process through libproc
//     (proc_pidinfo, proc_pidfdinfo on every process) would mean reading
//     another kernel structure whose layout changes between macOS versions,
//     without cgo. netstat reads the same kernel table (the pcblist sysctl)
//     and its -v columns have been stable for years; a change of its output
//     makes the parser fail, and a failed check refuses the connection.
//   - Both programs are run by absolute path (/usr/sbin/netstat, /bin/ps)
//     with a fixed, minimal environment, so neither PATH nor the caller's
//     locale or DYLD variables change what runs or how it prints. They are
//     part of the sealed, read-only system volume.
//   - The pid column is the kernel's record of the process that last used the
//     socket. A program without root cannot make a root process hold its
//     socket, and its own listening socket shows its own pid, so a squatter on
//     the port is named with its own user and refused.
//   - A pid could, in theory, be reused between netstat and ps: the squatter
//     exits and a root process gets its number. The sockets are therefore read
//     a second time after the users are known (sameHolders): a socket that
//     outlived the lookup still has its process, so the user found is that
//     process's. A socket that closed or changed hands in between fails the
//     check.
//   - A connection not yet accepted shows pid 0; the verdict then rests on the
//     listening sockets, all of which must be root's, as on Linux.
func defaultServicePeerCheck(conn net.Conn) error {
	addr := conn.RemoteAddr().String()
	srv, err := addrPortOf(conn.RemoteAddr())
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	var before []netstatRow
	end, table, err := serviceEnd(conn, func() ([]TCPRow, error) {
		rows, table, err := readNetstatTCP(srv.Port())
		before = rows
		return table, err
	})
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	if err := checkRootService(addr, end, table); err != nil {
		return err
	}
	out, err := netstatTCP()
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	after, err := parseNetstatDarwin(out)
	if err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	if err := sameHolders(before, after, end); err != nil {
		return &ServicePeerError{Addr: addr, Err: err}
	}
	return nil
}

// unknownOwner stands for a process whose user could not be found: never
// root, so a socket of unknown owner is refused.
const unknownOwner = ^uint32(0) - 1

// toolEnv is the environment netstat and ps run with.
var toolEnv = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}

// netstatTCP is the text of netstat -anv -p tcp.
func netstatTCP() (string, error) {
	cmd := exec.Command("/usr/sbin/netstat", "-anv", "-p", "tcp") // #nosec G204 -- fixed arguments
	cmd.Env = toolEnv
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("netstat: %w", err)
	}
	return string(out), nil
}

// readNetstatTCP reads the TCP table and fills in the owner of the sockets
// on port (the only ones the verdict looks at). A socket no process holds yet
// (pid 0: a connection still waiting to be accepted) is left as 0, and the
// verdict then goes by the listening sockets, as on Linux. It also returns
// the rows with their pids, for sameHolders.
func readNetstatTCP(port uint16) ([]netstatRow, []TCPRow, error) {
	out, err := netstatTCP()
	if err != nil {
		return nil, nil, err
	}
	rows, err := parseNetstatDarwin(out)
	if err != nil {
		return nil, nil, err
	}
	uids := map[int]uint32{}
	table := make([]TCPRow, 0, len(rows))
	for i, r := range rows {
		if r.Local.Port() == port && r.PID > 0 {
			uid, ok := uids[r.PID]
			if !ok {
				uid = processUID(r.PID)
				uids[r.PID] = uid
			}
			rows[i].Owner = uid
		}
		table = append(table, rows[i].TCPRow)
	}
	return rows, table, nil
}

// processUID is the user a process runs as (its effective user), from ps
// (any user may ask).
func processUID(pid int) uint32 {
	cmd := exec.Command("/bin/ps", "-o", "uid=", "-p", strconv.Itoa(pid)) // #nosec G204 -- a pid netstat listed
	cmd.Env = toolEnv
	out, err := cmd.Output()
	if err != nil {
		return unknownOwner
	}
	uid, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 32)
	if err != nil {
		return unknownOwner
	}
	return uint32(uid) // #nosec G115 -- ParseUint above bounds it to 32 bits
}
