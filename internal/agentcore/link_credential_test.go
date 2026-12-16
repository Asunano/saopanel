package agentcore

// The agent half of the enrollment handshake: Welcome carries a one-time nct_,
// the agent persists it 0600 and dials with it on the next reconnect.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func TestAgentPersistsIssuedCredential(t *testing.T) {
	const issued = "nct_" + "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	tokenPath := filepath.Join(t.TempDir(), "etc", "agent", "token")
	l := newAgentLink(t, Options{Token: "enr_bootstrap", TokenFile: tokenPath, Version: "test"})
	defer l.stop()

	if l.auth != "Bearer enr_bootstrap" {
		t.Fatalf("first Authorization = %q, want the enrollment token", l.auth)
	}
	l.welcomeWith(0, 0, issued)

	waitFor(t, "credential file", func() bool {
		raw, err := os.ReadFile(tokenPath)
		return err == nil && strings.TrimSpace(string(raw)) == issued
	})
	info, err := os.Stat(tokenPath)
	if err != nil {
		t.Fatalf("stat credential: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("credential mode = %04o, want 0600", perm)
	}
	dir, err := os.Stat(filepath.Dir(tokenPath))
	if err != nil {
		t.Fatalf("stat credential dir: %v", err)
	}
	if perm := dir.Mode().Perm(); perm != 0o700 {
		t.Fatalf("credential dir mode = %04o, want 0700", perm)
	}

	// Drop the link: the reconnect must dial with the issued credential, which
	// also proves a.opts.Token was switched before the next handshake.
	l.conn.Close()
	var second acceptedConn
	select {
	case second = <-l.accepted:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not reconnect after the issued credential")
	}
	if second.err != nil {
		t.Fatalf("reconnect upgrade: %v", second.err)
	}
	if second.auth != "Bearer "+issued {
		t.Fatalf("reconnect Authorization = %q, want the issued nct_", second.auth)
	}
	readUntil(t, second.conn, protocol.TypeHello, 5*time.Second)
	second.conn.Close()
}

// TestCredentialFileWriteIsAtomic pins the helper's contract without a panel:
// the file is replaced at 0600 even when the old mode was wider.
func TestCredentialFileWriteIsAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent", "token")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeCredentialFile(path, "nct_new"); err != nil {
		t.Fatalf("write credential: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(raw)); got != "nct_new" {
		t.Fatalf("token = %q, want nct_new", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("mode = %04o, want 0600", perm)
	}
}
