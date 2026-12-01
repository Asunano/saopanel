package main

import (
	"net"
	"strings"
)

// publicListen reports whether addr exposes the panel beyond this host. The
// policy fails closed: an address we cannot classify is treated as public.
// A bare ":8080" binds every interface and is public; localhost and any
// loopback IP are not.
func publicListen(addr string) bool {
	addr = strings.TrimSpace(addr)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	if host == "" {
		return true
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		// A hostname could resolve to loopback, but we do not trust DNS for a
		// security decision. Treat it as public.
		return true
	}
	return !ip.IsLoopback()
}
