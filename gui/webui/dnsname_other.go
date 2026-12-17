//go:build !windows

package webui

import (
	"context"
	"net"
	"os"
	"strings"
	"time"
)

// fullDNSName is the computer's fully qualified DNS name, as the resolver
// gives it for the host name (/etc/hosts, then DNS with the search
// domains), "" when it has none. It waits at most two seconds.
func fullDNSName() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cname, err := net.DefaultResolver.LookupCNAME(ctx, h)
	if err != nil {
		return ""
	}
	cname = strings.TrimSuffix(cname, ".")
	if !strings.Contains(cname, ".") {
		return ""
	}
	return cname
}
