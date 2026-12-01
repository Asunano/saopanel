package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/store"
)

func TestTOTPKeyFileAndMissingKey(t *testing.T) {
	h := newTOTPHarness(t)
	h.enable(t)
	keyPath := filepath.Join(h.dir, "secrets", "auth.key")
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("key file: %v", err)
	}
	if runtime.GOOS != "windows" {
		assertKeyPermissions(t, keyPath)
	}

	h.db.Close()
	if err := os.Remove(keyPath); err != nil {
		t.Fatalf("remove key: %v", err)
	}
	ResetTOTPKeyCache()
	db2, err := store.Open(context.Background(), h.dbPath)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db2.Close()
	if _, err := NewWithKey(db2.SQL(), keyPath); !errors.Is(err, ErrTOTPKeyMissing) {
		t.Fatalf("missing key err = %v", err)
	}
}

func assertKeyPermissions(t *testing.T, keyPath string) {
	t.Helper()
	fi, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("auth.key mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Dir(keyPath))
	if err != nil {
		t.Fatal(err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("secrets dir mode = %v, want 0700", di.Mode().Perm())
	}
}

type auditRecorder struct {
	mu   sync.Mutex
	data []byte
	evs  []audit.Event
}

func (r *auditRecorder) Emit(_ context.Context, ev audit.Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.evs = append(r.evs, ev)
	r.data = append(r.data, b...)
	r.data = append(r.data, '\n')
}

func (r *auditRecorder) Events() []audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]audit.Event(nil), r.evs...)
}

func (r *auditRecorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.data)
}

func TestSecretAndCodesNeverReachStorageOrAudit(t *testing.T) {
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })

	h := newTOTPHarness(t)
	setup, enabled, secret := h.enable(t)
	assertStatusHasNoSecret(t, h, setup.Secret, enabled.RecoveryCodes)

	// A failed login must not put the submitted code in the audit trail.
	wrong := wrongCodeFor(secret, h.now)
	_, _ = h.loginCode(t, wrong)
	assertNoPlaintextInDB(t, h, setup.Secret, enabled.RecoveryCodes)
	assertAuditIsClean(t, rec, setup.Secret, enabled.RecoveryCodes, wrong)
}

func assertStatusHasNoSecret(t *testing.T, h *totpHarness, secret string, codes []string) {
	t.Helper()
	status, err := h.svc.TOTPStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	statusJSON, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(statusJSON, []byte(secret)) {
		t.Fatalf("status leaks the secret: %s", statusJSON)
	}
	for _, code := range codes {
		if bytes.Contains(statusJSON, []byte(code)) {
			t.Fatalf("status leaks a recovery code: %s", statusJSON)
		}
	}
}

func assertNoPlaintextInDB(t *testing.T, h *totpHarness, secret string, codes []string) {
	t.Helper()
	if _, err := h.db.SQL().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatalf("wal checkpoint: %v", err)
	}
	for _, name := range []string{h.dbPath, h.dbPath + "-wal", h.dbPath + "-shm"} {
		raw, err := os.ReadFile(name)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatalf("read %s: %v", name, err)
		}
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("%s contains the plaintext TOTP secret", name)
		}
		for _, code := range codes {
			if bytes.Contains(raw, []byte(code)) {
				t.Fatalf("%s contains a plaintext recovery code", name)
			}
		}
	}
}

func assertAuditIsClean(t *testing.T, rec *auditRecorder, secret string, codes []string, wrong string) {
	t.Helper()
	auditText := rec.String()
	if auditText == "" {
		t.Fatal("no audit events were emitted")
	}
	if strings.Contains(auditText, secret) {
		t.Fatalf("audit leaks the secret: %s", auditText)
	}
	for _, code := range codes {
		if strings.Contains(auditText, code) {
			t.Fatalf("audit leaks a recovery code: %s", auditText)
		}
	}
	for _, ev := range rec.Events() {
		for key, value := range ev.Extra {
			lower := strings.ToLower(key)
			if lower == "code" || lower == "otp" || lower == "secret" ||
				strings.HasSuffix(lower, "_code") || strings.HasSuffix(lower, "_secret") {
				t.Fatalf("audit extra carries a sensitive key %q: %+v", key, ev)
			}
			if strings.Contains(evString(value), wrong) {
				t.Fatalf("audit leaks the submitted TOTP code: %+v", ev)
			}
		}
	}
	if !strings.Contains(auditText, "auth.2fa_setup_started") ||
		!strings.Contains(auditText, "auth.2fa_enabled") ||
		!strings.Contains(auditText, "auth.login_failed") {
		t.Fatalf("audit is missing expected events: %s", auditText)
	}
}
