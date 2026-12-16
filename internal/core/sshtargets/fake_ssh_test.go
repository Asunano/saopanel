package sshtargets

// A tiny in-process SSH server: enough key exchange, password/public-key auth,
// PTY, shell echo and direct-tcpip forwarding to exercise the dialer, the
// host-key confirmation flow, the session bridge and the jump chain without a
// real host.

import (
	"bufio"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

type fakeSSH struct {
	addr       string
	hostKey    ssh.PublicKey
	listener   net.Listener
	password   string
	authorized ssh.PublicKey
	cols       atomic.Uint32
	rows       atomic.Uint32

	mu    sync.Mutex
	conns []*ssh.ServerConn
	done  chan struct{}
}

func newFakeSSH(t *testing.T, password string, authorized ssh.PublicKey) *fakeSSH {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if password != "" && string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if authorized != nil && string(key.Marshal()) == string(authorized.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("unknown key")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakeSSH{
		addr: ln.Addr().String(), hostKey: signer.PublicKey(), listener: ln,
		password: password, authorized: authorized, done: make(chan struct{}),
	}
	go f.accept(cfg)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeSSH) Close() {
	select {
	case <-f.done:
		return
	default:
		close(f.done)
	}
	_ = f.listener.Close()
	f.mu.Lock()
	for _, c := range f.conns {
		_ = c.Close()
	}
	f.mu.Unlock()
}

func (f *fakeSSH) hostPort(t *testing.T) (string, int) {
	t.Helper()
	host, port, err := net.SplitHostPort(f.addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	var p int
	_, _ = fmt.Sscanf(port, "%d", &p)
	return host, p
}

func (f *fakeSSH) accept(cfg *ssh.ServerConfig) {
	for {
		conn, err := f.listener.Accept()
		if err != nil {
			return
		}
		go f.handle(conn, cfg)
	}
}

func (f *fakeSSH) handle(conn net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	f.mu.Lock()
	f.conns = append(f.conns, sc)
	f.mu.Unlock()
	go ssh.DiscardRequests(reqs)
	for newCh := range chans {
		switch newCh.ChannelType() {
		case "session":
			ch, chReqs, err := newCh.Accept()
			if err != nil {
				continue
			}
			go f.session(ch, chReqs)
		case "direct-tcpip":
			go f.forward(newCh)
		default:
			_ = newCh.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (f *fakeSSH) session(ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer func() { _ = ch.Close() }()
	started := false
	for req := range reqs {
		switch req.Type {
		case "pty-req":
			var p struct {
				Term   string
				Cols   uint32
				Rows   uint32
				Width  uint32
				Height uint32
				Modes  string
			}
			_ = ssh.Unmarshal(req.Payload, &p)
			f.cols.Store(p.Cols)
			f.rows.Store(p.Rows)
			_ = req.Reply(true, nil)
		case "window-change":
			var p struct{ Cols, Rows, Width, Height uint32 }
			_ = ssh.Unmarshal(req.Payload, &p)
			f.cols.Store(p.Cols)
			f.rows.Store(p.Rows)
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			if !started {
				started = true
				go f.echo(ch)
			}
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func (f *fakeSSH) echo(ch ssh.Channel) {
	_, _ = io.WriteString(ch, "fake-ssh> ")
	reader := bufio.NewReader(ch)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimSpace(line)
		if cmd == "exit" {
			_ = ch.Close()
			return
		}
		_, _ = fmt.Fprintf(ch, "got:%s\r\nfake-ssh> ", cmd)
	}
}

func (f *fakeSSH) forward(newCh ssh.NewChannel) {
	var p struct {
		DestAddr   string
		DestPort   uint32
		OriginAddr string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(newCh.ExtraData(), &p); err != nil {
		_ = newCh.Reject(ssh.ConnectionFailed, "bad payload")
		return
	}
	ch, reqs, err := newCh.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	target, err := net.Dial("tcp", net.JoinHostPort(p.DestAddr, fmt.Sprint(p.DestPort)))
	if err != nil {
		_ = ch.Close()
		return
	}
	go func() { _, _ = io.Copy(target, ch); _ = target.Close() }()
	_, _ = io.Copy(ch, target)
	_ = ch.Close()
}

// privateKeyPEM is a fresh unencrypted ed25519 private key and its public half.
func privateKeyPEM(t *testing.T) (string, ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("client key: %v", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("client signer: %v", err)
	}
	return string(pem.EncodeToMemory(block)), signer.PublicKey()
}
