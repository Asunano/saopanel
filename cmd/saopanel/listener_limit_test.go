package main

import (
	"net"
	"sync"
	"testing"
)

type fixedAddr string

func (a fixedAddr) Network() string { return "tcp" }
func (a fixedAddr) String() string  { return string(a) }

type testConn struct {
	net.Conn
	remote net.Addr
}

func (c *testConn) RemoteAddr() net.Addr { return c.remote }

type fakeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func newFakeListener(n int) *fakeListener {
	return &fakeListener{conns: make(chan net.Conn, n), closed: make(chan struct{})}
}

func (l *fakeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *fakeListener) Close() error {
	l.once.Do(func() { close(l.closed) })
	return nil
}

func (l *fakeListener) Addr() net.Addr { return fixedAddr("127.0.0.1:0") }

func TestConnLimiterGlobalAndPerIP(t *testing.T) {
	global := newConnLimiter(2, 1)
	key1, ok := global.acquire(fixedAddr("203.0.113.1:1234"))
	if !ok {
		t.Fatal("first connection rejected")
	}
	if _, ok := global.acquire(fixedAddr("203.0.113.2:1234")); !ok {
		t.Fatal("second connection rejected")
	}
	if _, ok := global.acquire(fixedAddr("203.0.113.3:1234")); ok {
		t.Fatal("global limit did not reject the third connection")
	}
	global.release(key1)
	if _, ok := global.acquire(fixedAddr("203.0.113.3:1234")); !ok {
		t.Fatal("released global slot was not reusable")
	}

	perIP := newConnLimiter(10, 1)
	if _, ok := perIP.acquire(fixedAddr("203.0.113.4:1234")); !ok {
		t.Fatal("first per-IP connection rejected")
	}
	if _, ok := perIP.acquire(fixedAddr("203.0.113.4:5678")); ok {
		t.Fatal("per-IP limit did not reject the second connection")
	}
	if _, ok := perIP.acquire(fixedAddr("127.0.0.1:1111")); !ok {
		t.Fatal("loopback must bypass the per-IP cap")
	}
	if _, ok := perIP.acquire(fixedAddr("127.0.0.1:2222")); !ok {
		t.Fatal("loopback health path was capped")
	}
}

func TestLimitedListenerDropsPerIPOverflow(t *testing.T) {
	fl := newFakeListener(52)
	peers := make([]net.Conn, 0, 52)
	queue := func(remote string) {
		client, peer := net.Pipe()
		fl.conns <- &testConn{Conn: client, remote: fixedAddr(remote)}
		peers = append(peers, peer)
	}
	for i := 0; i < maxConnectionsPerIP+1; i++ {
		queue("203.0.113.8:1234")
	}
	queue("127.0.0.1:3333")

	ln := newLimitedListener(fl, 1000, maxConnectionsPerIP)
	defer ln.Close()
	accepted := make([]net.Conn, 0, maxConnectionsPerIP)
	for i := 0; i < maxConnectionsPerIP; i++ {
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		accepted = append(accepted, c)
	}
	c, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if got := c.RemoteAddr().String(); got != "127.0.0.1:3333" {
		t.Fatalf("overflow drop accepted %q, want loopback", got)
	}
	_ = c.Close()
	for _, conn := range accepted {
		_ = conn.Close()
	}
	for _, peer := range peers {
		_ = peer.Close()
	}
}
