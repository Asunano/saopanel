package bff

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/pkg/clientjwt"
)

// readOnlySeen is what the agent double saw for one read-only call.
type readOnlySeen struct {
	auth, method, path string
}

func captureReadOnly(seen *readOnlySeen) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.auth = r.Header.Get("Authorization")
		seen.method = r.Method
		seen.path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
}

func TestReadOnlyGETSignsClientJWT(t *testing.T) {
	key := newPanelKey(t)
	var seen readOnlySeen
	srv := httptest.NewServer(captureReadOnly(&seen))
	defer srv.Close()

	// The token file is deliberately absent: read-only mode must not read it.
	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	c.SetReadOnly("pc_panel-1", []string{"*:read"})
	c.SetSigner(key)

	resp, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, NodeID: "n1", Path: "/v1/files/roots",
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.Status != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("response = %d %q", resp.Status, resp.Body)
	}
	if seen.method != http.MethodGet || seen.path != "/v1/files/roots" {
		t.Fatalf("agent saw %s %s", seen.method, seen.path)
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(seen.auth, prefix) {
		t.Fatalf("authorization = %q, want a Bearer token", seen.auth)
	}
	token := strings.TrimPrefix(seen.auth, prefix)
	claims, err := clientjwt.Verify(key.PublicKey(), token, clientjwt.VerifyOptions{
		Now: time.Now(), Audience: "agent:n1", NodeID: "n1", RequiredScope: "*:read",
	})
	if err != nil {
		t.Fatalf("verify client jwt: %v", err)
	}
	if claims.Issuer != "saopanel" || claims.Audience != "agent:n1" || claims.NodeID != "n1" {
		t.Fatalf("issuer/audience/node = %q/%q/%q", claims.Issuer, claims.Audience, claims.NodeID)
	}
	if claims.Subject != "pc_panel-1" || claims.ClientID != "pc_panel-1" || claims.Role != "reader" {
		t.Fatalf("sub/client_id/role = %q/%q/%q", claims.Subject, claims.ClientID, claims.Role)
	}
	if len(claims.Scopes) != 1 || claims.Scopes[0] != "*:read" {
		t.Fatalf("scopes = %v, want [*:read]", claims.Scopes)
	}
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

func TestReadOnlyRefusesWriteBeforeSending(t *testing.T) {
	key := newPanelKey(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()

	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	c.SetReadOnly("pc_panel-1", []string{"*:read"})
	c.SetSigner(key)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
				Method: method, NodeID: "n1", Path: "/v1/files",
			})
			if !errors.Is(err, ErrReadOnly) {
				t.Fatalf("err = %v, want ErrReadOnly", err)
			}
		})
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("agent received %d requests, want 0", got)
	}
}

func TestReadOnlyRequiresNodeID(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()

	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	c.SetReadOnly("pc_panel-1", []string{"*:read"})
	c.SetSigner(newPanelKey(t))

	for _, nodeID := range []string{"", "   "} {
		_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
			Method: http.MethodGet, NodeID: nodeID, Path: "/v1/files/roots",
		})
		if !errors.Is(err, ErrRequestInvalid) {
			t.Fatalf("NodeID %q: err = %v, want ErrRequestInvalid", nodeID, err)
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("agent received %d requests, want 0", got)
	}
}

func TestReadOnlyWithoutSignerFailsClosed(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer srv.Close()

	c := New(filepath.Join(t.TempDir(), "absent.token"), testLogger())
	c.SetReadOnly("pc_panel-1", []string{"*:read"})

	_, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, NodeID: "n1", Path: "/v1/files/roots",
	})
	if !errors.Is(err, ErrReadOnly) || !errors.Is(err, ErrApprovalUnavailable) {
		t.Fatalf("err = %v, want ErrReadOnly and ErrApprovalUnavailable", err)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("agent received %d requests, want 0", got)
	}
}

func TestNormalModeStillUsesStaticToken(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	var seen readOnlySeen
	srv := httptest.NewServer(captureReadOnly(&seen))
	defer srv.Close()

	c := New(writeToken(t, token, 0o600), testLogger())
	if _, err := c.Do(context.Background(), srv.URL, ProxyRequest{
		Method: http.MethodGet, Path: "/v1/files/roots",
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if seen.auth != "Bearer "+token {
		t.Fatalf("authorization = %q, want the static token", seen.auth)
	}
	if c.creds.readOnly {
		t.Fatal("normal client is read-only")
	}
}
