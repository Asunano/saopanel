package database

import (
	"net"
	"strconv"
	"strings"
)

// joinHostPort brackets IPv6 exactly once: pasted `[::1]` must not become `[[::1]]`.
func joinHostPort(host, port string) string {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	return net.JoinHostPort(host, port)
}

func validPort(port string) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n < 65536
}
