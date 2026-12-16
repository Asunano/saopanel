package sshtargets

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
)

func newTestService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	svc := New(Options{
		DB: db.SQL(), KeyPath: filepath.Join(dir, "state", "secrets", "ssh.key"),
		TicketTTL: time.Minute,
	})
	return svc, db.SQL()
}

func createPasswordTarget(t *testing.T, svc *Service, host string, port int) View {
	t.Helper()
	view, err := svc.Create(context.Background(), Input{
		Name: "fake", Host: host, Port: port, User: "root",
		AuthType: AuthPassword, Secret: "s3cret",
	}, "admin")
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	return view
}

func TestCreateEncryptsSecretAndNeverReturnsIt(t *testing.T) {
	svc, db := newTestService(t)
	view := createPasswordTarget(t, svc, "127.0.0.1", 22)
	if !view.HasSecret || view.HasSecret == false {
		t.Fatal("view must report has_secret")
	}
	if strings.Contains(view.KnownHosts, "s3cret") {
		t.Fatal("secret leaked into view")
	}
	var cipher string
	if err := db.QueryRow(`SELECT secret_cipher FROM ssh_targets WHERE id = ?`, view.ID).
		Scan(&cipher); err != nil {
		t.Fatalf("read ciphertext: %v", err)
	}
	if !strings.HasPrefix(cipher, "v1:") {
		t.Fatalf("ciphertext = %q, want the v1 envelope", cipher)
	}
	if strings.Contains(cipher, "s3cret") {
		t.Fatal("plaintext credential is stored in the row")
	}
	// A different key must not open this ciphertext.
	other := New(Options{DB: db, KeyPath: filepath.Join(t.TempDir(), "other.key")})
	if _, err := other.Probe(context.Background(), view.ID); !errors.Is(err, ErrKeyMissing) {
		t.Fatalf("probe with another key = %v, want ErrKeyMissing", err)
	}
}

func TestValidateRejectsBadTargets(t *testing.T) {
	cases := []struct {
		name string
		in   Input
	}{
		{"missing name", Input{Host: "h", User: "u", AuthType: AuthPassword, Secret: "x"}},
		{"bad port", Input{Name: "n", Host: "h", Port: 70000, User: "u", AuthType: AuthPassword, Secret: "x"}},
		{"host with port", Input{Name: "n", Host: "h:22", User: "u", AuthType: AuthPassword, Secret: "x"}},
		{"missing user", Input{Name: "n", Host: "h", AuthType: AuthPassword, Secret: "x"}},
		{"bad auth", Input{Name: "n", Host: "h", User: "u", AuthType: "telnet", Secret: "x"}},
		{"missing secret", Input{Name: "n", Host: "h", User: "u", AuthType: AuthPassword}},
		{"bad known_hosts", Input{Name: "n", Host: "h", User: "u", AuthType: AuthPassword, Secret: "x", KnownHosts: "not a host key"}},
	}
	for _, tc := range cases {
		if _, err := Validate(tc.in, true); err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
	}
}

func TestUpdateKeepsSecretWhenBlank(t *testing.T) {
	svc, db := newTestService(t)
	view := createPasswordTarget(t, svc, "127.0.0.1", 22)
	var before string
	_ = db.QueryRow(`SELECT secret_cipher FROM ssh_targets WHERE id = ?`, view.ID).Scan(&before)
	updated, err := svc.Update(context.Background(), view.ID, Input{
		Name: "renamed", Host: "127.0.0.1", Port: 22, User: "root",
		AuthType: AuthPassword, Secret: "",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "renamed" || !updated.HasSecret {
		t.Fatalf("updated = %+v", updated)
	}
	var after string
	_ = db.QueryRow(`SELECT secret_cipher FROM ssh_targets WHERE id = ?`, view.ID).Scan(&after)
	if before != after {
		t.Fatal("blank update replaced the stored credential")
	}
	if _, err := svc.Update(context.Background(), view.ID, Input{
		Name: "renamed", Host: "127.0.0.1", Port: 22, User: "root",
		AuthType: AuthKey, Secret: "",
	}); err == nil {
		t.Fatal("changing auth_type without a new credential was accepted")
	}
}

func TestTicketBindsActorRemoteAndIsOneUse(t *testing.T) {
	svc, _ := newTestService(t)
	fake := newFakeSSH(t, "s3cret", nil)
	host, port := fake.hostPort(t)
	view := createPasswordTarget(t, svc, host, port)
	ctx := context.Background()
	probe, err := svc.Probe(ctx, view.ID)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if _, _, err := svc.MintTicket(ctx, view.ID, "admin", "1.2.3.4", 80, 24); !errors.Is(err, ErrHostKeyUnconfirmed) {
		t.Fatalf("ticket before confirmation = %v", err)
	}
	if _, err := svc.ConfirmHostKey(ctx, view.ID, probe.Fingerprint); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	token, _, err := svc.MintTicket(ctx, view.ID, "admin", "1.2.3.4", 100, 30)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if _, err := svc.ConsumeTicket(token, "other", "1.2.3.4"); !errors.Is(err, ErrTicketInvalid) {
		t.Fatalf("wrong actor = %v", err)
	}
	tk, err := svc.ConsumeTicket(token, "admin", "1.2.3.4")
	if err != nil || tk.TargetID != view.ID || tk.Cols != 100 || tk.Rows != 30 {
		t.Fatalf("consume = %+v, %v", tk, err)
	}
	if _, err := svc.ConsumeTicket(token, "admin", "1.2.3.4"); !errors.Is(err, ErrTicketInvalid) {
		t.Fatalf("second consume = %v", err)
	}
}
