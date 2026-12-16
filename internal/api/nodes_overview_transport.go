package api

// Outbound half of the direct overview: the HTTP client, its redirect policy,
// the timeout classifier and the SSRF dial guard. It is split from the handler
// so each file stays within the architecture budget and the security boundary
// is readable on its own.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

func (o Options) overviewClient() *http.Client {
	timeout := o.OverviewTimeout
	if timeout <= 0 {
		timeout = overviewDefaultTimeout
	}
	return &http.Client{
		Transport: overviewTransport,
		Timeout:   timeout,
		// Never follow a redirect: the Cookie header is attached to this
		// request and must not travel to a host the operator did not set.
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func overviewTimedOut(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var nerr net.Error
	return errors.As(err, &nerr) && nerr.Timeout()
}

// overviewTransport is the SSRF guard that runs after DNS. It rejects
// unspecified, multicast and link-local destinations (including the cloud
// metadata address) and dials the checked address directly, so a second DNS
// lookup cannot swap in a forbidden answer. Loopback and RFC1918 are allowed:
// public_url is set by an administrator and a secondary panel may legitimately
// be on the same host or LAN. The admin-only route is the trust boundary for
// that choice, not an IP class table.
var overviewTransport = newOverviewTransport()

func newOverviewTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := resolveOverviewHost(ctx, host)
			if err != nil {
				return nil, err
			}
			var firstErr error
			for _, ip := range ips {
				if err := checkOverviewIP(ip); err != nil {
					if firstErr == nil {
						firstErr = err
					}
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				if firstErr == nil {
					firstErr = err
				}
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("secondary panel host %s has no usable address", host)
			}
			return nil, firstErr
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ExpectContinueTimeout: time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       90 * time.Second,
	}
}

// overviewLiteralIPError rejects a literal address at URL-validation time so a
// forbidden target never reaches the dialer. Hostnames are checked again after
// DNS in checkOverviewIP.
func overviewLiteralIPError(host string) error {
	ip, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return nil
	}
	return checkOverviewIP(ip)
}

func resolveOverviewHost(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip}, nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve secondary panel host: %w", err)
	}
	return ips, nil
}

var overviewMetadataIPs = []netip.Addr{
	netip.MustParseAddr("169.254.169.254"),
	netip.MustParseAddr("100.100.100.200"),
	netip.MustParseAddr("fd00:ec2::254"),
}

var overviewMetadataHosts = map[string]bool{
	"metadata":                   true,
	"metadata.google.internal":   true,
	"metadata.goog":              true,
	"instance-data":              true,
	"instance-data.ec2.internal": true,
}

func checkOverviewIP(ip netip.Addr) error {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return errors.New("secondary panel resolved to an invalid address")
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return fmt.Errorf("secondary panel address %s is not a unicast destination", ip)
	}
	for _, blocked := range overviewMetadataIPs {
		if ip == blocked {
			return fmt.Errorf("secondary panel address %s is a metadata endpoint", ip)
		}
	}
	return nil
}

func isOverviewMetadataHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	return overviewMetadataHosts[host]
}
