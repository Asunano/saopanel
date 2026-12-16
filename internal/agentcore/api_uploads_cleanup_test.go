package agentcore

// Cleanup and restart behaviour of the chunked-upload staging area.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/store"
	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

// TestUploadSessionCleanup covers the periodic pass directly: an expired row
// and its file go, a stale completing claim returns to open, and an orphan file
// old enough to be garbage is removed.
func TestUploadSessionCleanup(t *testing.T) {
	fx := newUploadFixture(t)
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "cleanup.bin"), Size: 4,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	fx.clock.at = apiTestNow.Add(uploadSessionTTL + time.Minute)
	fx.s.uploads.purgeExpired(context.Background())
	fx.assertNoSession(t, res.UploadID)

	// A completing row whose handler died is returned to open after an hour.
	res, rec = fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "stale.bin"), Size: 4,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init stale: %d (%s)", rec.Code, rec.Body)
	}
	if _, err := fx.s.uploads.repo.ClaimComplete(context.Background(), res.UploadID); err != nil {
		t.Fatalf("claim complete: %v", err)
	}
	old := fx.clock.Now().Add(-2 * uploadStaleComplete).UnixMilli()
	if _, err := fx.db.SQL().Exec(`UPDATE upload_sessions SET updated_at = ? WHERE id = ?`,
		old, res.UploadID); err != nil {
		t.Fatalf("age session: %v", err)
	}
	fx.s.uploads.purgeExpired(context.Background())
	var state string
	if err := fx.db.SQL().QueryRow(`SELECT state FROM upload_sessions WHERE id = ?`,
		res.UploadID).Scan(&state); err != nil || state != string(uploadrepo.StateOpen) {
		t.Fatalf("state after stale reset = %q, %v", state, err)
	}
	if rec := fx.cancel(t, res.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("cancel stale: %d (%s)", rec.Code, rec.Body)
	}

	// An old unreferenced .part file is removed; a fresh one is not.
	orphan := filepath.Join(fx.stagingDir(), "0123456789abcdef0123456789abcdef.part")
	if err := os.WriteFile(orphan, []byte("x"), 0o600); err != nil {
		t.Fatalf("write orphan: %v", err)
	}
	fresh := filepath.Join(fx.stagingDir(), "fedcba9876543210fedcba9876543210.part")
	if err := os.WriteFile(fresh, []byte("x"), 0o600); err != nil {
		t.Fatalf("write fresh: %v", err)
	}
	oldTime := time.Now().Add(-2 * uploadOrphanAge)
	if err := os.Chtimes(orphan, oldTime, oldTime); err != nil {
		t.Fatalf("age orphan: %v", err)
	}
	fx.s.uploads.purgeExpired(context.Background())
	if _, err := os.Lstat(orphan); !os.IsNotExist(err) {
		t.Fatalf("old orphan survived cleanup: %v", err)
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Fatalf("fresh staging file removed: %v", err)
	}
	_ = os.Remove(fresh)
}

// TestUploadSessionStartupRecovery proves a restart discards every session: no
// request from the previous process can still be streaming.
func TestUploadSessionStartupRecovery(t *testing.T) {
	fx := newUploadFixture(t)
	res, rec := fx.initUpload(t, agentapi.UploadInitRequest{
		Path: filepath.Join(fx.root, "www", "restart.bin"), Size: 4,
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	fx.s.uploads.recoverSessions()
	fx.assertNoSession(t, res.UploadID)
}

// helpers local to this file ------------------------------------------------

func (fx *uploadFixture) assertNoSession(t *testing.T, id string) {
	t.Helper()
	assertUploadSessionGone(t, fx.db, fx.s.uploads, id)
}

// assertUploadSessionGone is shared with the approval fixture, whose server is
// built from the same pieces but a different struct.
func assertUploadSessionGone(t *testing.T, db *store.DB, m *uploadManager, id string) {
	t.Helper()
	var rows int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM upload_sessions WHERE id = ?`, id).Scan(&rows); err != nil {
		t.Fatalf("count session: %v", err)
	}
	if rows != 0 {
		t.Fatalf("session %s still present", id)
	}
	if temp, _ := m.tempFor(id); temp != "" {
		if _, err := os.Lstat(temp); !os.IsNotExist(err) {
			t.Fatalf("staging file for %s still present", id)
		}
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		t.Fatalf("read staging dir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), id) {
			t.Fatalf("staging entry %s left behind", entry.Name())
		}
	}
}
