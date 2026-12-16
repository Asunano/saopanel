package api

// Shared fixtures for the P5a-2 identity endpoint tests: audit capture, token
// hashing and the SQL assertions that keep plaintext out of the database.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/store"
)

// nodeAuditTap collects every identity event in-order. The buffer is large
// enough for each test's mutations, so a missing event fails instead of
// blocking a handler on a full channel.
type nodeAuditTap struct{ ch chan audit.Event }

func (a nodeAuditTap) Emit(_ context.Context, ev audit.Event) { a.ch <- ev }

func tapNodeAudit(t *testing.T) nodeAuditTap {
	t.Helper()
	tap := nodeAuditTap{ch: make(chan audit.Event, 32)}
	audit.SetSink(tap)
	t.Cleanup(func() { audit.SetSink(nil) })
	return tap
}

func takeNodeAudit(t *testing.T, tap nodeAuditTap, event string) audit.Event {
	t.Helper()
	for {
		select {
		case ev := <-tap.ch:
			if ev.Event == event {
				return ev
			}
		default:
			t.Fatalf("no %q audit event arrived", event)
			return audit.Event{}
		}
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func createNodeForIdentity(t *testing.T, h http.Handler, admin *http.Cookie, id string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/nodes", `{"node_id":"`+id+`","name":"`+id+`"}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create node %s = %d: %s", id, rec.Code, rec.Body.String())
	}
}

// rotateNode performs one rotation and decodes the one-time response.
func rotateNode(t *testing.T, h http.Handler, admin *http.Cookie, id string) nodeRotateResponse {
	t.Helper()
	rec := doJSON(t, h, http.MethodPost, "/api/nodes/"+id+"/rotate", "", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate %s = %d: %s", id, rec.Code, rec.Body.String())
	}
	var body nodeRotateResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

// assertEnrollmentRow proves only the hash and display prefix reached SQLite.
func assertEnrollmentRow(t *testing.T, db *store.DB, body nodeEnrollResponse) {
	t.Helper()
	var hash, prefix, nodeID, expires string
	if err := db.SQL().QueryRow(`SELECT token_hash, token_prefix, node_id, expires_at
		FROM node_enrollments WHERE id = ?`, body.EnrollmentID).
		Scan(&hash, &prefix, &nodeID, &expires); err != nil {
		t.Fatalf("read enrollment: %v", err)
	}
	if hash != sha256Hex(body.Token) || len(hash) != 64 || hash == body.Token {
		t.Fatalf("stored token_hash is not the sha256 of the returned token")
	}
	if prefix != "enr_"+strings.TrimPrefix(body.Token, "enr_")[:8] || nodeID != "n1" {
		t.Fatalf("stored prefix/node = %q/%q", prefix, nodeID)
	}
	if expires != body.ExpiresAt {
		t.Fatalf("stored expires_at = %q, want %q", expires, body.ExpiresAt)
	}
}

// nodeCredentialColumns reads the fast-path projection a rotate must keep in
// sync with the one-time response.
func nodeCredentialColumns(t *testing.T, db *store.DB, id string) (hash, prefix string, epoch int, issued, status string) {
	t.Helper()
	if err := db.SQL().QueryRow(`SELECT credential_hash, credential_prefix, credential_epoch,
		COALESCE(credential_issued_at, ''), status FROM nodes WHERE node_id = ?`, id).
		Scan(&hash, &prefix, &epoch, &issued, &status); err != nil {
		t.Fatalf("read node credential: %v", err)
	}
	return
}

// assertOldGenerationRetiring proves IssueCredential's overlap: epoch-1 is no
// longer current but remains verifiable for a short window.
func assertOldGenerationRetiring(t *testing.T, db *store.DB, id string, epoch int) {
	t.Helper()
	var status, notAfter string
	if err := db.SQL().QueryRow(`SELECT status, COALESCE(not_after, '')
		FROM node_credentials WHERE node_id = ? AND epoch = ?`, id, epoch).
		Scan(&status, &notAfter); err != nil {
		t.Fatalf("read old generation: %v", err)
	}
	if status != "retiring" || notAfter == "" {
		t.Fatalf("old generation = %q/%q, want retiring with an overlap", status, notAfter)
	}
}
