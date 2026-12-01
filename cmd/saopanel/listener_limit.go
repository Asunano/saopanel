package main

import (
	"net"
	"net/netip"
	"strings"
	"sync"
)

const (
	maxGlobalConnections = 500
	maxConnectionsPerIP  = 50
)

// connLimiter counts live TCP connections. The map only contains addresses
// that currently hold a connection; release removes empty entries, so there is
// no background goroutine and no unbounded history.
type connLimiter struct {
	mu     sync.Mutex
	global int
	byIP   map[string]int
	maxAll int
	maxPer int
}

func newConnLimiter(maxAll, maxPer int) *connLimiter {
	return &connLimiter{byIP: make(map[string]int), maxAll: maxAll, maxPer: maxPer}
}

func (l *connLimiter) acquire(remote net.Addr) (string, bool) {
	addr, key := connAddress(remote)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.maxAll > 0 && l.global >= l.maxAll {
		return key, false
	}
	// Loopback is the local health-check / rescue path. It still consumes a
	// global slot, but a busy browser on the same address cannot lock it out.
	if l.maxPer > 0 && !addr.IsLoopback() && l.byIP[key] >= l.maxPer {
		return key, false
	}
	l.global++
	if key != "" {
		l.byIP[key]++
	}
	return key, true
}

func (l *connLimiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.global > 0 {
		l.global--
	}
	if key == "" {
		return
	}
	if n := l.byIP[key]; n > 1 {
		l.byIP[key] = n - 1
	} else {
		delete(l.byIP, key)
	}
}

// connAddress returns the canonical address and bucket key. An unparseable
// RemoteAddr is not loopback and shares one bounded "unknown" bucket.
func connAddress(remote net.Addr) (netip.Addr, string) {
	if remote == nil {
		return netip.Addr{}, "unknown"
	}
	raw := strings.TrimSpace(remote.String())
	if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = strings.Trim(host, "[]")
	}
	addr, err := netip.ParseAddr(strings.Trim(raw, "[]"))
	if err != nil {
		return netip.Addr{}, "unknown"
	}
	addr = addr.Unmap()
	return addr, addr.String()
}

type limitedListener struct {
	net.Listener
	lim *connLimiter
}

func newLimitedListener(inner net.Listener, maxAll, maxPer int) net.Listener {
	if inner == nil {
		return nil
	}
	return &limitedListener{Listener: inner, lim: newConnLimiter(maxAll, maxPer)}
}

// Accept drops an over-limit connection and keeps accepting. The server never
// sees the rejected socket, which is the listener-level rejection the threat
// model asks for; the client gets a reset rather than an application response.
func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		key, ok := l.lim.acquire(c.RemoteAddr())
		if !ok {
			_ = c.Close()
			continue
		}
		return &limitedConn{Conn: c, lim: l.lim, key: key}, nil
	}
}

type limitedConn struct {
	net.Conn
	lim  *connLimiter
	key  string
	once sync.Once
}

func (c *limitedConn) Close() error {
	c.once.Do(func() { c.lim.release(c.key) })
	return c.Conn.Close()
}
