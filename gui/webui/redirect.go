package webui

// The web interface is HTTPS only, on one port. A browser given http:// for
// that port used to get Go's bare "Client sent an HTTP request to an HTTPS
// server". The listener here looks at the first byte of each connection: a
// TLS handshake starts with 0x16 and carries on to the HTTPS server as
// before; anything else is read as a plain HTTP request and answered with a
// redirect to the same address over https://, and nothing more. The allow
// list applies first, as for HTTPS: an address not on it gets the same
// refusal, not the redirect.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
)

// sniffTimeout is how long a new connection may take to send its first
// byte, and a plain HTTP one to send its request.
var sniffTimeout = 10 * time.Second

// redirectListener hands TLS connections on and answers plain HTTP ones.
type redirectListener struct {
	net.Listener
	s     *Server
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
	err   error
}

func (s *Server) newRedirectListener(ln net.Listener) *redirectListener {
	l := &redirectListener{Listener: ln, s: s, conns: make(chan net.Conn), done: make(chan struct{})}
	go l.loop()
	return l
}

func (l *redirectListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, l.err
	}
}

func (l *redirectListener) Close() error {
	err := l.Listener.Close()
	l.finish(net.ErrClosed)
	return err
}

func (l *redirectListener) finish(err error) {
	l.once.Do(func() {
		l.err = err
		close(l.done)
	})
}

func (l *redirectListener) loop() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				time.Sleep(50 * time.Millisecond)
				continue
			}
			l.finish(err)
			return
		}
		go l.sniff(c)
	}
}

// sniff reads the first byte without losing it.
func (l *redirectListener) sniff(c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(sniffTimeout))
	br := bufio.NewReaderSize(c, 4096)
	first, err := br.Peek(1)
	if err != nil {
		_ = c.Close()
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	if first[0] == 0x16 {
		select {
		case l.conns <- &peekedConn{Conn: c, r: br}:
		case <-l.done:
			_ = c.Close()
		}
		return
	}
	l.s.redirectPlain(c, br)
}

// peekedConn reads through the buffer that holds the peeked byte.
type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (p *peekedConn) Read(b []byte) (int, error) { return p.r.Read(b) }

// hostPattern is what a Host header may hold to be used in the redirect: a
// name, an IPv4 address or a bracketed IPv6 one, with an optional port.
var hostPattern = regexp.MustCompile(`^(\[[0-9A-Fa-f:.%a-zA-Z]+\]|[A-Za-z0-9.-]+)(:[0-9]{1,5})?$`)

// redirectPlain answers one plain HTTP request on the HTTPS port.
func (s *Server) redirectPlain(c net.Conn, br *bufio.Reader) {
	defer func() { _ = c.Close() }()
	_ = c.SetDeadline(time.Now().Add(sniffTimeout))
	ip, ipOK := connAddr(c)
	req, err := http.ReadRequest(bufio.NewReader(io.LimitReader(br, maxLoginBody)))
	if err != nil {
		writePlain(c, http.StatusBadRequest, "This port takes HTTPS only. Use https:// in the address.\n", "")
		return
	}
	if s.o.Allow != nil && (!ipOK || !s.o.Allow(ip)) {
		if line, dropped := s.refused.allowLine(ip, s.o.Now()); line {
			detail := "not on the allow list: " + req.Method + " " + req.URL.Path + " (plain HTTP)"
			if dropped > 0 {
				detail += fmt.Sprintf(" (%d more refused requests not logged)", dropped)
			}
			who := ""
			if ipOK {
				who = ip.String()
			}
			s.o.Log.Log(EventRefused, "", who, req.UserAgent(), detail)
		}
		writePlain(c, http.StatusForbidden, "This address may not use this computer's web interface.\n", "")
		return
	}
	// A request in absolute form (GET http://other/...) has its Host taken
	// from that URL by Go; browsers never send it, so it gets this address.
	host := req.Host
	if req.URL.IsAbs() || !hostPattern.MatchString(host) {
		host = c.LocalAddr().String()
	} else if _, _, err := net.SplitHostPort(host); err != nil {
		// No port given (a proxy in front): keep the one this came in on.
		if _, port, err := net.SplitHostPort(c.LocalAddr().String()); err == nil {
			host = net.JoinHostPort(strings.Trim(host, "[]"), port)
		}
	}
	path := req.URL.RequestURI()
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		path = "/"
	}
	writePlain(c, http.StatusPermanentRedirect, "", "https://"+host+path)
}

func connAddr(c net.Conn) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(c.RemoteAddr().String())
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap(), true
}

func writePlain(w io.Writer, code int, body, location string) {
	var b strings.Builder
	fmt.Fprintf(&b, "HTTP/1.1 %d %s\r\n", code, http.StatusText(code))
	if location != "" {
		fmt.Fprintf(&b, "Location: %s\r\n", location)
	}
	b.WriteString("Content-Type: text/plain; charset=utf-8\r\nX-Content-Type-Options: nosniff\r\nCache-Control: no-store\r\nConnection: close\r\n")
	fmt.Fprintf(&b, "Content-Length: %d\r\n\r\n%s", len(body), body)
	_, _ = io.WriteString(w, b.String())
}
