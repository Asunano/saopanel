package agentcore

// Cloud metadata SSRF boundary. Only the metadata endpoints are refused:
// loopback, private ranges and public addresses remain available because an
// administrator's diagnostics need them. Domain names are resolved and every
// resolved address is inspected before any connection is opened, and the
// dialer resolves again so DNS rebinding cannot slip past the check.

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
)

var errNetTargetBlocked = errors.New("target is a cloud metadata address")
var errNetNoAddress = errors.New("host resolved to no addresses")

var netBlockedMetadataIPs = []net.IP{
	net.ParseIP("169.254.169.254"),
	net.ParseIP("169.254.170.2"),
	net.ParseIP("100.100.100.200"),
	net.ParseIP("fd00:ec2::254"),
	net.ParseIP("fe80::a9fe:a9fe"),
}

var netBlockedMetadataHosts = map[string]bool{
	"metadata.google.internal":   true,
	"metadata.goog":              true,
	"instance-data":              true,
	"instance-data.ec2.internal": true,
	"metadata":                   true,
	"metadata.azure.com":         true,
}

func netBlockedHostName(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	return netBlockedMetadataHosts[h]
}

func netBlockedIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, blocked := range netBlockedMetadataIPs {
		if ip.Equal(blocked) {
			return true
		}
	}
	return false
}

func netBlockedHostLiteral(host string) bool {
	if netBlockedHostName(host) {
		return true
	}
	return netBlockedIP(net.ParseIP(host))
}

// resolveAllowedNetIPs resolves host and returns all addresses only after
// confirming that none of them is a cloud metadata endpoint.
func resolveAllowedNetIPs(ctx context.Context, host string) ([]net.IP, error) {
	if netBlockedHostName(host) {
		return nil, errNetTargetBlocked
	}
	if ip := net.ParseIP(host); ip != nil {
		if netBlockedIP(ip) {
			return nil, errNetTargetBlocked
		}
		return []net.IP{ip}, nil
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		if addr.IP == nil {
			continue
		}
		if netBlockedIP(addr.IP) {
			return nil, errNetTargetBlocked
		}
		out = append(out, addr.IP)
	}
	if len(out) == 0 {
		return nil, errNetNoAddress
	}
	return out, nil
}

// checkNetURLTarget is called for every redirect hop: the scheme stays
// http(s), the blocked-name list is applied and all resolved IPs are checked.
func checkNetURLTarget(ctx context.Context, u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("redirect target must use http or https")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("redirect target has no host")
	}
	_, err := resolveAllowedNetIPs(ctx, host)
	return err
}
