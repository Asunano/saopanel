package sshtargets

// Dialing: TCP (direct or through another target), host-key verification,
// public-key/password authentication. The returned *dialed owns the whole
// chain so closing a target session also closes its jump connections.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	dialTimeout       = 15 * time.Second
	maxJumpDepth      = 4
	handshakeDeadline = 20 * time.Second
)

type dialed struct {
	client   *ssh.Client
	closeAll func()
}

func (d *dialed) Close() {
	if d == nil || d.closeAll == nil {
		return
	}
	d.closeAll()
}

// connect opens one SSH client, following proxy_jump when set.
func (s *Service) connect(ctx context.Context, id string, depth int, seen map[string]bool) (*dialed, error) {
	if depth > maxJumpDepth {
		return nil, fieldErr("proxy_jump", "the jump chain is deeper than 4")
	}
	if seen[id] {
		return nil, fieldErr("proxy_jump", "the jump chain contains a cycle")
	}
	seen[id] = true
	t, err := s.mustGet(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.keyGuard(ctx); err != nil {
		return nil, err
	}
	cfg, err := s.clientConfig(t)
	if err != nil {
		return nil, err
	}
	conn, cleanup, err := s.transport(ctx, t, depth, seen)
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(handshakeDeadline))
	cc, chans, reqs, err := ssh.NewClientConn(conn, t.Address(), cfg)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		cleanup()
		return nil, classifyDialError(err)
	}
	client := ssh.NewClient(cc, chans, reqs)
	return &dialed{client: client, closeAll: func() {
		_ = client.Close()
		cleanup()
	}}, nil
}

// transport returns a raw stream to addr. A jump target contributes a
// direct-tcpip channel; the jump's own trust and credential were already
// checked by connect.
func (s *Service) transport(ctx context.Context, t Target, depth int, seen map[string]bool) (net.Conn, func(), error) {
	if t.ProxyJump != "" {
		jump, err := s.connect(ctx, t.ProxyJump, depth+1, seen)
		if err != nil {
			return nil, nil, err
		}
		conn, err := jump.client.DialContext(ctx, "tcp", t.Address())
		if err != nil {
			jump.Close()
			return nil, nil, fmt.Errorf("%w: jump dial: %v", ErrUnreachable, err)
		}
		return conn, func() {
			_ = conn.Close()
			jump.Close()
		}, nil
	}
	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", t.Address())
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	return conn, func() { _ = conn.Close() }, nil
}

// clientConfig builds authentication and the known_hosts verifier.
func (s *Service) clientConfig(t Target) (*ssh.ClientConfig, error) {
	secret, err := s.cipher.open(t.SecretCipher, t.ID)
	if err != nil {
		return nil, err
	}
	auth, err := authMethods(t.AuthType, secret)
	if err != nil {
		return nil, err
	}
	verify, err := hostKeyCallback(t.KnownHosts)
	if err != nil {
		return nil, err
	}
	return &ssh.ClientConfig{
		User:            t.User,
		Auth:            auth,
		HostKeyCallback: verify,
		Timeout:         dialTimeout,
	}, nil
}

func authMethods(kind AuthType, secret string) ([]ssh.AuthMethod, error) {
	switch kind {
	case AuthPassword:
		return []ssh.AuthMethod{ssh.Password(secret)}, nil
	case AuthKey:
		signer, err := ssh.ParsePrivateKey([]byte(secret))
		if err != nil {
			return nil, fieldErr("private_key", "is not a usable unencrypted private key")
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	default:
		return nil, fieldErr("auth_type", "must be password or key")
	}
}

// classifyDialError separates "no route/key exchange" from "server rejected the
// credential" without ever echoing a secret. The underlying text stays in the
// wrapped error for the panel log only.
func classifyDialError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrHostKeyUnconfirmed) || errors.Is(err, ErrHostKeyMismatch) {
		return err
	}
	if strings.Contains(err.Error(), "unable to authenticate") ||
		strings.Contains(err.Error(), "no supported methods remain") {
		return fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	return fmt.Errorf("%w: %v", ErrUnreachable, err)
}

// probeHostKey performs a handshake and returns the server key. Authentication
// may fail; the key is captured during key exchange, which is all a probe
// needs. When known_hosts is already set, a mismatch is returned as an error
// rather than silently accepted.
func (s *Service) probeHostKey(ctx context.Context, t Target, depth int, seen map[string]bool) (ssh.PublicKey, error) {
	if err := s.keyGuard(ctx); err != nil {
		return nil, err
	}
	auth, err := s.probeAuth(t)
	if err != nil {
		return nil, err
	}
	var (
		captured ssh.PublicKey
		verify   error
	)
	known, _ := hostKeyCallback(t.KnownHosts)
	cfg := &ssh.ClientConfig{
		User: t.User,
		Auth: auth,
		HostKeyCallback: func(host string, remote net.Addr, key ssh.PublicKey) error {
			captured = key
			if t.KnownHosts != "" {
				verify = known(host, remote, key)
			}
			return verify
		},
		Timeout: dialTimeout,
	}
	conn, cleanup, err := s.transport(ctx, t, depth, seen)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	_ = conn.SetDeadline(time.Now().Add(handshakeDeadline))
	cc, chans, reqs, hsErr := ssh.NewClientConn(conn, t.Address(), cfg)
	_ = conn.SetDeadline(time.Time{})
	if captured == nil {
		return nil, classifyDialError(hsErr)
	}
	if verify != nil {
		return nil, verify
	}
	if cc != nil {
		ssh.NewClient(cc, chans, reqs).Close()
	}
	return captured, nil
}

// probeAuth falls back to an empty password when the stored private key cannot
// be parsed, so an operator can confirm the host key before repairing the key.
func (s *Service) probeAuth(t Target) ([]ssh.AuthMethod, error) {
	secret, err := s.cipher.open(t.SecretCipher, t.ID)
	if err != nil {
		return nil, err
	}
	auth, err := authMethods(t.AuthType, secret)
	if err == nil {
		return auth, nil
	}
	return []ssh.AuthMethod{ssh.Password("")}, nil
}
