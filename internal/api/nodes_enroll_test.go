package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/nodehub"
)

func TestNodeEnrollDefaultTTLAndHashedToken(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	tap := tapNodeAudit(t)

	before := time.Now()
	rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll",
		`{"node_id":"n1","name":"edge-1","labels":{"env":"prod"}}`, admin, "")
	after := time.Now()
	if rec.Code != http.StatusCreated {
		t.Fatalf("enroll = %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	var body nodeEnrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.EnrollmentID, "ne_") || !strings.HasPrefix(body.Token, "enr_") ||
		body.NodeID != "n1" {
		t.Fatalf("enroll body = %+v", body)
	}
	expires, err := time.Parse(time.RFC3339, body.ExpiresAt)
	if err != nil {
		t.Fatalf("expires_at %q: %v", body.ExpiresAt, err)
	}
	if expires.Before(before.Add(24*time.Hour-time.Second)) || expires.After(after.Add(24*time.Hour+time.Second)) {
		t.Fatalf("expires_at = %v, want the 24h default between %v and %v",
			expires, before.Add(24*time.Hour), after.Add(24*time.Hour))
	}

	assertEnrollmentRow(t, db, body)
	// Enrollment only mints a token; the agent's Hello creates the node row.
	var nodes int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM nodes`).Scan(&nodes); err != nil {
		t.Fatal(err)
	}
	if nodes != 0 {
		t.Fatalf("enroll created %d nodes rows, want 0", nodes)
	}

	ev := takeNodeAudit(t, tap, "node.enrollment.created")
	if ev.Actor != "admin" || ev.Extra["enrollment_id"] != body.EnrollmentID || ev.Extra["node_id"] != "n1" {
		t.Fatalf("audit = %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), body.Token) {
		t.Fatalf("audit leaked the enrollment token: %s", raw)
	}
}

func TestNodeEnrollExplicitTTLAndValidation(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")

	before := time.Now()
	rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll",
		`{"node_id":"n1","ttl_seconds":600}`, admin, "")
	after := time.Now()
	if rec.Code != http.StatusCreated {
		t.Fatalf("enroll 600s = %d: %s", rec.Code, rec.Body.String())
	}
	var body nodeEnrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	expires, err := time.Parse(time.RFC3339, body.ExpiresAt)
	if err != nil {
		t.Fatal(err)
	}
	if expires.Before(before.Add(600*time.Second-time.Second)) || expires.After(after.Add(600*time.Second+time.Second)) {
		t.Fatalf("expires_at = %v, want 10m from now", expires)
	}

	for _, tc := range []struct {
		name, body string
	}{
		{"below minimum", `{"node_id":"n2","ttl_seconds":299}`},
		{"above maximum", `{"node_id":"n2","ttl_seconds":604801}`},
		{"negative", `{"node_id":"n2","ttl_seconds":-1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll", tc.body, admin, "")
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
			if code := decodedErrorCode(t, rec); code != "args_invalid" {
				t.Fatalf("code = %q", code)
			}
		})
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll", `{"node_id":"n2"}`, admin, ""); rec.Code != http.StatusCreated {
		t.Fatalf("5m lower bound omitted: %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll",
		`{"node_id":"n2","ttl_seconds":300}`, admin, ""); rec.Code != http.StatusCreated {
		t.Fatalf("exactly 5m = %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll", `{}`, admin, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing node_id = %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll", `{"node_id":"bad id"}`, admin, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid node_id = %d", rec.Code)
	}
}

func TestNodeRotateAdvancesEpochAndRetiresOld(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodeForIdentity(t, h, admin, "n1")
	tap := tapNodeAudit(t)

	firstBody := rotateNode(t, h, admin, "n1")
	if firstBody.Epoch != 1 || firstBody.NodeID != "n1" || !strings.HasPrefix(firstBody.Token, "nct_") ||
		firstBody.Prefix != "nct_"+strings.TrimPrefix(firstBody.Token, "nct_")[:8] {
		t.Fatalf("first rotate = %+v", firstBody)
	}
	hash, prefix, epoch, issued, status := nodeCredentialColumns(t, db, "n1")
	if hash != sha256Hex(firstBody.Token) || prefix != firstBody.Prefix || epoch != 1 ||
		issued == "" || status != nodehub.NodeStatusPendingActivation {
		t.Fatalf("nodes row = %q/%q/%d/%q/%q", hash, prefix, epoch, issued, status)
	}

	secondBody := rotateNode(t, h, admin, "n1")
	if secondBody.Epoch != 2 || secondBody.Token == firstBody.Token {
		t.Fatalf("second rotate = %+v", secondBody)
	}
	hash, _, epoch, _, _ = nodeCredentialColumns(t, db, "n1")
	if hash != sha256Hex(secondBody.Token) || epoch != 2 {
		t.Fatalf("current row did not move to epoch 2: %q/%d", hash, epoch)
	}
	assertOldGenerationRetiring(t, db, "n1", 1)
	// Only the hash is stored; the plaintext exists in the response once.
	var stored int
	if err := db.SQL().QueryRow(`SELECT COUNT(1) FROM node_credentials
		WHERE credential_hash IN (?, ?)`, firstBody.Token, secondBody.Token).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatal("a plaintext credential was stored")
	}
	for _, token := range []string{firstBody.Token, secondBody.Token} {
		if _, err := reg.VerifyCredential(context.Background(), token, "n1"); err != nil {
			t.Fatalf("verify %s: %v", token, err)
		}
	}

	ev := takeNodeAudit(t, tap, "node.credential.rotated")
	if ev.Extra["node_id"] != "n1" || ev.Extra["epoch"] != 1 {
		t.Fatalf("first rotate audit = %+v", ev)
	}
	ev = takeNodeAudit(t, tap, "node.credential.rotated")
	if ev.Extra["epoch"] != 2 {
		t.Fatalf("second rotate audit = %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), firstBody.Token) || strings.Contains(string(raw), secondBody.Token) {
		t.Fatalf("rotate audit leaked a token: %s", raw)
	}

	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/ghost/rotate", "", admin, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("rotate unknown = %d, want 404", rec.Code)
	}
}

func TestNodeRevokeMarksRowAndRejectsCredential(t *testing.T) {
	h, _, reg, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodeForIdentity(t, h, admin, "n1")
	rotated := doJSON(t, h, http.MethodPost, "/api/nodes/n1/rotate", "", admin, "")
	if rotated.Code != http.StatusOK {
		t.Fatalf("rotate = %d: %s", rotated.Code, rotated.Body.String())
	}
	var rotateBody nodeRotateResponse
	if err := json.Unmarshal(rotated.Body.Bytes(), &rotateBody); err != nil {
		t.Fatal(err)
	}
	tap := tapNodeAudit(t)

	rec := doJSON(t, h, http.MethodPost, "/api/nodes/n1/revoke", "", admin, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("revoke body = %q, want empty", rec.Body.String())
	}
	var status, revoked string
	if err := db.SQL().QueryRow(`SELECT status, COALESCE(revoked_at, '') FROM nodes WHERE node_id = 'n1'`).
		Scan(&status, &revoked); err != nil {
		t.Fatal(err)
	}
	if status != nodehub.NodeStatusRevoked || revoked == "" {
		t.Fatalf("row = %q/%q, want revoked with revoked_at", status, revoked)
	}
	if _, err := reg.VerifyCredential(context.Background(), rotateBody.Token, "n1"); !errors.Is(err, nodehub.ErrRevoked) {
		t.Fatalf("verify revoked credential = %v, want ErrRevoked", err)
	}
	ev := takeNodeAudit(t, tap, "node.revoked")
	if ev.Extra["node_id"] != "n1" {
		t.Fatalf("revoke audit = %+v", ev)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), rotateBody.Token) {
		t.Fatalf("revoke audit leaked the credential")
	}
	// Revoking an already revoked row stays a no-op 204.
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/n1/revoke", "", admin, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("second revoke = %d", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/ghost/revoke", "", admin, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown = %d, want 404", rec.Code)
	}
}

func TestNodeDeleteConfirmAndRetiredStatus(t *testing.T) {
	h, _, _, db := newNodesAPI(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	createNodeForIdentity(t, h, admin, "n1")
	tap := tapNodeAudit(t)

	if rec := doJSON(t, h, http.MethodDelete, "/api/nodes/n1?confirm=wrong", "", admin, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("wrong confirm = %d, want 400", rec.Code)
	}
	if rec := doJSON(t, h, http.MethodDelete, "/api/nodes/ghost?confirm=ghost", "", admin, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown delete = %d, want 404", rec.Code)
	}
	rec := doJSON(t, h, http.MethodDelete, "/api/nodes/n1?confirm=n1", "", admin, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	var status string
	if err := db.SQL().QueryRow(`SELECT status FROM nodes WHERE node_id = 'n1'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != nodehub.NodeStatusRetired {
		t.Fatalf("status = %q, want retired", status)
	}
	ev := takeNodeAudit(t, tap, "node.retired")
	if ev.Extra["node_id"] != "n1" {
		t.Fatalf("retire audit = %+v", ev)
	}
	// The row is soft-retired, so it remains visible and a repeat is a no-op.
	if rec := doJSON(t, h, http.MethodGet, "/api/nodes", "", admin, ""); rec.Code != http.StatusOK {
		t.Fatalf("list = %d", rec.Code)
	}
}

func TestNodeIdentityAuthStatusAndCSRF(t *testing.T) {
	h, _, _, _ := newNodesAPI(t)

	if rec := doJSON(t, h, http.MethodPost, "/api/nodes/enroll", `{"node_id":"n1"}`, nil, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous enroll = %d, want 401", rec.Code)
	}
	operator := rbacLoginCookie(t, h, "alice", "Operator#12345")
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/nodes/enroll"},
		{http.MethodPost, "/api/nodes/n1/rotate"},
		{http.MethodPost, "/api/nodes/n1/revoke"},
		{http.MethodDelete, "/api/nodes/n1?confirm=n1"},
	} {
		if rec := doJSON(t, h, tc.method, tc.path, `{"node_id":"n1"}`, operator, ""); rec.Code != http.StatusForbidden {
			t.Fatalf("operator %s %s = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}

	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/nodes/enroll"},
		{http.MethodGet, "/api/nodes/n1/rotate"},
		{http.MethodGet, "/api/nodes/n1/revoke"},
		{http.MethodPut, "/api/nodes/enroll"},
	} {
		if rec := doJSON(t, h, tc.method, tc.path, "", admin, ""); rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s = %d, want 405", tc.method, tc.path, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/nodes/enroll", strings.NewReader(`{"node_id":"n1"}`))
	req.AddCookie(admin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "csrf_invalid") {
		t.Fatalf("enroll without CSRF = %d: %s", rec.Code, rec.Body.String())
	}
}
