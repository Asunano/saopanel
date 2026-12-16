package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"saopanel/internal/bff"
)

// TestBFFWriterLeaseConflictMapsTo423 is the P8-4 API contract: every proxied
// mutation funnels its transport error through writeInventoryFailure, and a
// live foreign holder becomes 423 with the holder/epoch a client can show.
func TestBFFWriterLeaseConflictMapsTo423(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	expires := time.Unix(1_700_000_090, 0).UTC()
	client.err = &bff.WriterLeaseConflictError{
		NodeID: "n1", HolderPanelID: "panel-b", Epoch: 7, ExpiresAt: expires,
	}

	rec := doJSON(t, h, http.MethodPut,
		"/api/v1/files/content?path=%2Fsrv%2Fapp.txt", "hello", admin, "")
	if rec.Code != http.StatusLocked {
		t.Fatalf("status = %d, want 423: %s", rec.Code, rec.Body.String())
	}
	var env errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode: %v (body %q)", err, rec.Body.String())
	}
	if env.Error.Code != "node_write_lease_conflict" {
		t.Fatalf("code = %q, want node_write_lease_conflict", env.Error.Code)
	}
	if env.Error.NodeID != "n1" || env.Error.HolderPanelID != "panel-b" || env.Error.Epoch != 7 {
		t.Fatalf("lease payload = %+v, want node n1 holder panel-b epoch 7", env.Error)
	}
	if env.Error.ExpiresAt != expires.Format(time.RFC3339) {
		t.Fatalf("expires_at = %q, want %q", env.Error.ExpiresAt, expires.Format(time.RFC3339))
	}
}

// TestBFFWriterLeaseUnavailableMapsTo503: a panel that cannot evaluate the
// lease must fail closed instead of guessing the node is writable.
func TestBFFWriterLeaseUnavailableMapsTo503(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	client.err = errors.Join(bff.ErrWriterLeaseUnavailable, errors.New("database is locked"))

	rec := doJSON(t, h, http.MethodPost,
		"/api/v1/files/directories?path=%2Fsrv%2Fnew", `{}`, admin, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "node_write_lease_unavailable" {
		t.Fatalf("code = %q, want node_write_lease_unavailable", code)
	}
}

// TestBFFJobReadUsesNoLeaseMapping pins the read half at the API seam: a GET
// for a job is proxied normally and never enters the write-lease branch. The
// guard-level proof that it performs no repository call is in
// internal/bff/lease_test.go.
func TestBFFJobReadUsesNoLeaseMapping(t *testing.T) {
	h, _, client := newBFFAdminGateHandler(t)
	admin := rbacLoginCookie(t, h, "admin", "saopanel2026")
	client.resp = bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}

	rec := doJSON(t, h, http.MethodGet, "/api/v1/jobs/job_1", "", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("job read = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 {
		t.Fatalf("job read reached the BFF %d time(s), want 1", client.calls)
	}
}
