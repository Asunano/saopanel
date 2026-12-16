package sshtargets

// Host-key trust for external targets. The UI never accepts a connection on an
// unknown fingerprint: probe shows the SHA256 digest, confirm re-probes and
// stores the exact key it saw, and the dialer verifies that key on every later
// connection.
//
// known_hosts is stored as one OpenSSH line. Parsing accepts any number of
// lines, so an operator may paste a familiar known_hosts body; the dialer
// compares the presented public key, not the host pattern.

import (
	"bytes"
	"fmt"
	"net"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// parseKnownHosts returns every public key in the text. Blank lines and
// comments are ignored; any malformed non-comment line is an error, because a
// half-understood trust file is worse than none.
func parseKnownHosts(raw string) ([]ssh.PublicKey, error) {
	keys := make([]ssh.PublicKey, 0, 1)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		marker, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line + "\n"))
		if err != nil {
			return nil, err
		}
		if marker != "" {
			// @revoked means "refuse this key"; @cert-authority needs a CA and
			// host certificates. Neither is supported by a single-target pin.
			return nil, fmt.Errorf("marker %q is not supported in an SSH target known_hosts", marker)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// hostKeyCallback verifies the key presented by the server against the stored
// keys. An empty store refuses the handshake with ErrHostKeyUnconfirmed; a
// different key refuses it with ErrHostKeyMismatch. A mismatch is never
// auto-accepted (that is the MITM window the confirmation flow exists for).
func hostKeyCallback(raw string) (ssh.HostKeyCallback, error) {
	keys, err := parseKnownHosts(raw)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return func(string, net.Addr, ssh.PublicKey) error {
			return ErrHostKeyUnconfirmed
		}, nil
	}
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		for _, want := range keys {
			if bytes.Equal(want.Marshal(), key.Marshal()) {
				return nil
			}
		}
		return fmt.Errorf("%w (presented %s)", ErrHostKeyMismatch, ssh.FingerprintSHA256(key))
	}, nil
}

// knownHostsLine renders the exact line confirm stores. The host pattern uses
// the address actually dialed, so a later `ssh` invocation sees the expected
// spelling.
func knownHostsLine(host string, port int, key ssh.PublicKey) string {
	addr := knownhosts.Normalize(net.JoinHostPort(strings.Trim(host, "[]"), fmt.Sprint(port)))
	return strings.TrimSpace(knownhosts.Line([]string{addr}, key))
}

// fingerprintOf returns the first stored key's digest; an empty/invalid store
// answers "".
func fingerprintOf(raw string) (string, error) {
	keys, err := parseKnownHosts(raw)
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", ErrHostKeyUnconfirmed
	}
	return ssh.FingerprintSHA256(keys[0]), nil
}
