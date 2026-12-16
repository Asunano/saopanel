package bff

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/panelkey"
	"saopanel/pkg/approvaltoken"
)

// approvalSeen is what the agent double saw for one approval-carrying call.
type approvalSeen struct {
	body, approval string
	contentLength  int64
}

func captureApproval(seen *approvalSeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen.body = string(body)
		seen.contentLength = r.ContentLength
		seen.approval = r.Header.Get("X-Approval-Token")
		w.Header().Set("ETag", `"file:new"`)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func newPanelKey(t *testing.T) *panelkey.Key {
	t.Helper()
	key, err := panelkey.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatalf("load panel key: %v", err)
	}
	return key
}

func TestDoSignsApprovalForWrite(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	key := newPanelKey(t)
	var got approvalSeen
	srv := httptest.NewServer(captureApproval(&got))
	defer srv.Close()

	h := http.Header{}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("If-Match", `"file:old"`)
	h.Set("X-Approval-Token", "browser-supplied")
	hdr := ProxyRequest{
		Method: http.MethodPut, Path: "/v1/files/content",
		RawQuery: "path=%2Fsrv%2Fapp.txt", Header: h,
		Body:      strings.NewReader("ignored"),
		BodyBytes: []byte("hello"),
		Approval:  &ApprovalRequest{NodeID: "n1", Tool: "files.write", Actor: "alice"},
	}
	c := New(writeToken(t, token, 0o600), testLogger())
	c.SetSigner(key)

	resp, err := c.Do(context.Background(), srv.URL, hdr)
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %d %q", resp.Status, resp.Body)
	}
	if got.body != "hello" || got.contentLength != int64(len("hello")) {
		t.Fatalf("agent body = %q, content-length = %d", got.body, got.contentLength)
	}
	if got.approval == "" || got.approval == "browser-supplied" {
		t.Fatalf("approval header = %q", got.approval)
	}

	wantHash := approvaltoken.ArgsHash(http.MethodPut,
		"/v1/files/content?path=%2Fsrv%2Fapp.txt", []byte("hello"))
	claims := verifyApproval(t, key, got.approval, "files.write", "alice", wantHash)
	if d := claims.ExpiresAt - claims.IssuedAt; d != 300 {
		t.Fatalf("exp - iat = %d, want 300", d)
	}
	if len(claims.JTI) != 32 {
		t.Fatalf("jti = %q, want 32 hex characters", claims.JTI)
	}
	if _, err := hex.DecodeString(claims.JTI); err != nil {
		t.Fatalf("jti = %q is not hex: %v", claims.JTI, err)
	}
}

func TestDoApprovalRiskPassthrough(t *testing.T) {
	key := newPanelKey(t)
	var got approvalSeen
	srv := httptest.NewServer(captureApproval(&got))
	defer srv.Close()

	c := New(writeToken(t, "risk-token", 0o600), testLogger())
	c.SetSigner(key)
	_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodDelete, Path: "/v1/files", RawQuery: "path=%2Fsrv%2Fapp.txt",
		BodyBytes: []byte{},
		Approval:  &ApprovalRequest{NodeID: "n2", Tool: "files.delete", Actor: "bob", Risk: "destructive"},
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), got.approval, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	if claims.Risk != "destructive" || claims.Tool != "files.delete" || claims.Actor != "bob" {
		t.Fatalf("claims = %+v", claims)
	}
	if want := approvaltoken.ArgsHash(http.MethodDelete, "/v1/files?path=%2Fsrv%2Fapp.txt", []byte{}); claims.ArgsHash != want {
		t.Fatalf("args_hash = %q, want %q", claims.ArgsHash, want)
	}
}

func TestDoWithoutSignerIsUnavailable(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
	}))
	defer srv.Close()

	c := New(writeToken(t, "no-signer", 0o600), testLogger())
	_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodPut, Path: "/v1/files/content", BodyBytes: []byte("hello"),
		Approval: &ApprovalRequest{NodeID: "n1", Tool: "files.write", Actor: "alice"},
	})
	if !errors.Is(err, ErrApprovalUnavailable) {
		t.Fatalf("err = %v, want ErrApprovalUnavailable", err)
	}
	if !errors.Is(err, ErrAgentAPIUnavailable) {
		t.Fatalf("err = %v, want it to wrap ErrAgentAPIUnavailable", err)
	}
	if calls != 0 {
		t.Fatalf("agent calls = %d, want 0", calls)
	}
}

// TestDoReadCarriesNoApprovalHeader keeps the read path unchanged: a browser's
// own X-Approval-Token is never forwarded, and no token is minted for a GET.
func TestDoReadCarriesNoApprovalHeader(t *testing.T) {
	var got approvalSeen
	srv := httptest.NewServer(captureApproval(&got))
	defer srv.Close()

	h := http.Header{}
	h.Set("X-Approval-Token", "browser-supplied")
	c := New(writeToken(t, "read-token", 0o600), testLogger())
	if _, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, Path: "/v1/files", RawQuery: "path=%2Fsrv", Header: h,
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if got.approval != "" {
		t.Fatalf("read carried approval header %q", got.approval)
	}
}

// verifyApproval parses one token with the panel key and checks every claim the
// agent will check: identity, node, tool, actor, hash and risk.
func verifyApproval(t *testing.T, key *panelkey.Key, token, tool, actor, argsHash string) approvaltoken.Claims {
	t.Helper()
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), token, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	for name, tc := range map[string]struct{ got, want string }{
		"iss":         {claims.Issuer, "saopanel"},
		"aud":         {claims.Audience, "agent:n1"},
		"client_id":   {claims.ClientID, "local"},
		"tool":        {claims.Tool, tool},
		"args_hash":   {claims.ArgsHash, argsHash},
		"node_id":     {claims.NodeID, "n1"},
		"actor":       {claims.Actor, actor},
		"role":        {claims.Role, "admin"},
		"risk":        {claims.Risk, "write"},
		"approval_id": {claims.ApprovalID, "panel:" + claims.JTI},
	} {
		if tc.got != tc.want {
			t.Fatalf("%s = %q, want %q", name, tc.got, tc.want)
		}
	}
	return claims
}

// TestDoSignsDestructiveSitesApproval covers the site surface on the BFF side:
// a destructive sites.delete token names the risk class the agent's route
// declares, and the confirm field stays in the body where args_hash binds it —
// the BFF has no confirm header to put it in.
func TestDoSignsDestructiveSitesApproval(t *testing.T) {
	key := newPanelKey(t)
	var got approvalSeen
	srv := httptest.NewServer(captureApproval(&got))
	defer srv.Close()

	body := []byte(`{"confirm":"blog"}`)
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	c := New(writeToken(t, "sites-token", 0o600), testLogger())
	c.SetSigner(key)

	if _, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodDelete, Path: "/v1/sites/blog", Header: h, BodyBytes: body,
		Approval: &ApprovalRequest{NodeID: "n1", Tool: ApprovalToolSitesDelete,
			Actor: "alice", Risk: ApprovalRiskDestructive},
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if got.body != string(body) {
		t.Fatalf("agent body = %q, want the confirm body %q", got.body, body)
	}
	claims, err := approvaltoken.ParseVerify(key.PublicKey(), got.approval, time.Now())
	if err != nil {
		t.Fatalf("verify approval: %v", err)
	}
	if claims.Risk != ApprovalRiskDestructive || claims.Tool != ApprovalToolSitesDelete {
		t.Fatalf("risk/tool = %q/%q", claims.Risk, claims.Tool)
	}
	if want := approvaltoken.ArgsHash(http.MethodDelete, "/v1/sites/blog", body); claims.ArgsHash != want {
		t.Fatalf("args_hash = %q, want %q (confirm must be hashed with the body)", claims.ArgsHash, want)
	}
}
