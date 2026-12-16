package api

// The approval endpoints carry the nonce that spends an approval, so their
// gate and their response shape are pinned here: only an administrator session
// may read a row, and a read never carries the nonce. The create response is
// the one exception — the creator needs its own nonce (web/src/api/file.ts
// approveWrite).

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

// approvalFixture wires the approval endpoints to a real approval service and
// a real auth service, so the gate is exercised over HTTP the way a browser
// session and a script key reach it.
type approvalFixture struct {
	handler   http.Handler
	approvals *approval.Service
}

func newApprovalFixture(t *testing.T) *approvalFixture {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "approvals.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{FlushEvery: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	t.Cleanup(func() { cancel(); w.Close(); _ = db.Close() })

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := auth.New(db.SQL())
	if _, err := svc.Setup(ctx, "admin", "saopanel2026"); err != nil {
		t.Fatalf("setup: %v", err)
	}
	for _, u := range []auth.UserCreate{
		{Username: "operator1", Password: "Operator#12345", Role: auth.RoleOperator},
		{Username: "readonly", Password: "Viewer#12345", Role: auth.RoleViewer},
	} {
		if _, err := svc.CreateUser(ctx, "admin", u); err != nil {
			t.Fatalf("create user %s: %v", u.Username, err)
		}
	}
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w, Logger: logger})
	if err != nil {
		t.Fatalf("approval service: %v", err)
	}
	return &approvalFixture{
		handler:   New(Options{Logger: logger, Auth: svc, Limiter: auth.NewLimiter(), Approvals: appr}),
		approvals: appr,
	}
}

// login returns the session cookie of one of the fixture's accounts.
func (f *approvalFixture) login(t *testing.T, user, pass string) *http.Cookie {
	t.Helper()
	return rbacLoginCookie(t, f.handler, user, pass)
}

// approvalRow creates a pending approval owned by somebody else.
func (f *approvalFixture) approvalRow(t *testing.T, tool, risk, actor string) approval.Approval {
	t.Helper()
	a, err := f.approvals.Create(context.Background(), approval.Request{
		Tool: tool, ArgsHash: approval.HashArgs(tool, nil), Risk: risk, Actor: actor,
	})
	if err != nil {
		t.Fatalf("create approval: %v", err)
	}
	return a
}

// assertNoNonce fails when the response carries a nonce. The key must be
// absent, not merely empty: an empty nonce is one copy-paste away from being
// a real one.
func assertNoApprovalNonce(t *testing.T, body []byte) {
	t.Helper()
	if strings.Contains(string(body), "nonce") {
		t.Fatalf("response carries a nonce: %s", body)
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if _, ok := decoded["nonce"]; ok {
		t.Fatalf("response has a nonce key: %s", body)
	}
	rows, _ := decoded["approvals"].([]any)
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if _, ok := m["nonce"]; ok {
			t.Fatalf("approval row has a nonce key: %v", m)
		}
	}
}

// TestApprovalReadsRequireAdmin pins the gate on the two reads: the rows
// carry the nonce that spends an approval, so a viewer and an operator are
// refused.
func TestApprovalReadsRequireAdmin(t *testing.T) {
	f := newApprovalFixture(t)
	row := f.approvalRow(t, "file.write", "write", "admin")
	operator := f.login(t, "operator1", "Operator#12345")
	viewer := f.login(t, "readonly", "Viewer#12345")

	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"operator", operator},
		{"viewer", viewer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := doJSON(t, f.handler, http.MethodGet, "/api/approvals", "", tc.cookie, "")
			if rec.Code != http.StatusForbidden {
				t.Fatalf("list = %d, want 403: %s", rec.Code, rec.Body.String())
			}
			rec = doJSON(t, f.handler, http.MethodGet, "/api/approvals/"+row.ID, "", tc.cookie, "")
			if rec.Code != http.StatusForbidden {
				t.Fatalf("detail = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestAdminApprovalReadsHideNonce pins the response shape: an administrator
// may read the rows, and the rows come back without the nonce. The stored row
// keeps it — only the response copy loses it.
func TestAdminApprovalReadsHideNonce(t *testing.T) {
	f := newApprovalFixture(t)
	row := f.approvalRow(t, "file.write", "write", "operator1")
	admin := f.login(t, "admin", "saopanel2026")

	rec := doJSON(t, f.handler, http.MethodGet, "/api/approvals", "", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoApprovalNonce(t, rec.Body.Bytes())

	rec = doJSON(t, f.handler, http.MethodGet, "/api/approvals/"+row.ID, "", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin detail = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoApprovalNonce(t, rec.Body.Bytes())

	stored, err := f.approvals.Get(context.Background(), row.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Nonce == "" {
		t.Fatal("the read cleared the stored nonce")
	}
}

// TestApprovalReadsRejectAPIKeys pins that the gate is the administrator
// session, not the role alone: a script key is not a session and may not
// read the approvals.
func TestApprovalReadsRejectAPIKeys(t *testing.T) {
	f := newApprovalFixture(t)
	admin := f.login(t, "admin", "saopanel2026")
	key := createAdminKey(t, f.handler, admin, "approvals-ci")

	rec := doJSON(t, f.handler, http.MethodGet, "/api/approvals", "", nil, key)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin key list = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, f.handler, http.MethodGet, "/api/approvals/a1", "", nil, key)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin key detail = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

// TestApprovalCreateReturnsNonceToCreator pins the one response that still
// carries the nonce: the creator needs it to spend the approval. The web file
// manager (web/src/api/file.ts approveWrite) reads it from here, so this is
// the regression guard for that flow.
func TestApprovalCreateReturnsNonceToCreator(t *testing.T) {
	f := newApprovalFixture(t)
	admin := f.login(t, "admin", "saopanel2026")

	rec := doJSON(t, f.handler, http.MethodPost, "/api/approvals",
		`{"tool":"file.write","args":{"path":"/tmp/x"},"risk":"write"}`, admin, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID    string `json:"id"`
		Nonce string `json:"nonce"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.ID == "" || created.Nonce == "" {
		t.Fatalf("create response lacks id or nonce: %s", rec.Body.String())
	}
	stored, err := f.approvals.Get(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Nonce != created.Nonce {
		t.Fatalf("stored nonce = %q, want %q", stored.Nonce, created.Nonce)
	}
}

// TestApprovalCreateAndDecideGates pins the write flow around the reads: a
// viewer may not request an approval, an operator may request and decide an
// ordinary one, and a destructive approval is decided by an administrator
// only. The decision answers without the nonce as well.
func TestApprovalCreateAndDecideGates(t *testing.T) {
	f := newApprovalFixture(t)
	viewer := f.login(t, "readonly", "Viewer#12345")
	operator := f.login(t, "operator1", "Operator#12345")
	admin := f.login(t, "admin", "saopanel2026")

	rec := doJSON(t, f.handler, http.MethodPost, "/api/approvals",
		`{"tool":"file.write"}`, viewer, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer create = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, f.handler, http.MethodPost, "/api/approvals",
		`{"tool":"file.write"}`, operator, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("operator create = %d: %s", rec.Code, rec.Body.String())
	}
	ordinary := approvalIDFrom(t, rec.Body.Bytes())
	rec = doJSON(t, f.handler, http.MethodPost, "/api/approvals/"+ordinary+"/approve",
		"{}", operator, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("operator approve = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoApprovalNonce(t, rec.Body.Bytes())

	rec = doJSON(t, f.handler, http.MethodPost, "/api/approvals",
		`{"tool":"file.remove","risk":"destructive"}`, operator, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("operator destructive create = %d: %s", rec.Code, rec.Body.String())
	}
	destructive := approvalIDFrom(t, rec.Body.Bytes())
	rec = doJSON(t, f.handler, http.MethodPost, "/api/approvals/"+destructive+"/approve",
		"{}", operator, "")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "admin_required") {
		t.Fatalf("operator destructive approve = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, f.handler, http.MethodPost, "/api/approvals/"+destructive+"/approve",
		"{}", admin, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("admin destructive approve = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoApprovalNonce(t, rec.Body.Bytes())
}

// approvalIDFrom reads the id out of a create response.
func approvalIDFrom(t *testing.T, body []byte) string {
	t.Helper()
	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.ID == "" {
		t.Fatalf("response has no approval id: %s", body)
	}
	return created.ID
}
