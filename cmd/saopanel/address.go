package main

// Public-address detection for the login URLs printed by `saopanel url`.
// Install.sh uses the same idea: ask a few plain-IP echo services for the
// server's public IPv4 and fall back to the outbound interface address when
// offline. A NAT VPS sees only its private NIC address locally, which is why
// the fallback alone is not enough for the login summary.

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

var publicIPURLs = []string{
	"https://api.ipify.org",
	"https://ipv4.icanhazip.com",
	"https://4.ipw.cn",
	"https://ifconfig.me/ip",
	"https://ipinfo.io/ip",
}

// publicIP returns SAOPANEL_PUBLIC_IP when set, otherwise the detected public
// IPv4, otherwise the host's outbound local address.
func publicIP() string {
	if v := strings.TrimSpace(os.Getenv("SAOPANEL_PUBLIC_IP")); v != "" {
		return v
	}
	if ip := detectPublicIP(context.Background(), &http.Client{Timeout: 2 * time.Second}, publicIPURLs); ip != "" {
		return ip
	}
	return localIP()
}

func detectPublicIP(ctx context.Context, client *http.Client, urls []string) string {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	for _, raw := range urls {
		if ip := fetchPublicIP(ctx, client, raw); ip != "" {
			return ip
		}
	}
	return ""
}

func fetchPublicIP(ctx context.Context, client *http.Client, raw string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "saopanel-url")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return ""
	}
	ip := strings.TrimSpace(string(body))
	if !isPublicIPv4(ip) {
		return ""
	}
	return ip
}

// isPublicIPv4 rejects private, loopback, CGNAT, link-local, multicast and
// reserved IPv4 ranges so a proxy returning a local address is not shown as
// the server's public IP.
func isPublicIPv4(raw string) bool {
	ip := net.ParseIP(strings.TrimSpace(raw))
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	switch {
	case v4[0] == 0 || v4[0] == 10 || v4[0] == 127:
		return false
	case v4[0] >= 224:
		return false
	case v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127:
		return false
	case v4[0] == 169 && v4[1] == 254:
		return false
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
		return false
	case v4[0] == 192 && v4[1] == 168:
		return false
	}
	return true
}

// localIP is the old outbound-interface fallback, kept for offline hosts.
func localIP() string {
	c, err := net.Dial("udp", "1.1.1.1:53")
	if err == nil {
		defer c.Close()
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP != nil && !a.IP.IsLoopback() && !a.IP.IsUnspecified() {
			return a.IP.String()
		}
	}
	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addrs, _ := iface.Addrs()
			for _, addr := range addrs {
				var ip net.IP
				switch v := addr.(type) {
				case *net.IPNet:
					ip = v.IP
				case *net.IPAddr:
					ip = v.IP
				}
				if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() && !ip4.IsUnspecified() {
					return ip4.String()
				}
			}
		}
	}
	return "127.0.0.1"
}

// hostForURL wraps an IPv6 literal in brackets.
func hostForURL(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}
