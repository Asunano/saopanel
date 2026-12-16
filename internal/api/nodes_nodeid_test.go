package api

// P5b: every proxied agent call carries the node it targets, because a
// read-only panel's credential binds that node as both aud and node_id
// (docs/design/agent-api.md §3.1-3.3). These tests pin both halves of the
// contract: the handlers hand the resolved node id to the BFF, and a
// read-only BFF turns it into a verifiable client JWT instead of the static
// local-admin token.

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/panelkey"
	"saopanel/pkg/clientjwt"
)

// nodeIDAgentSeen is what the agent double saw for one read-only call.
type nodeIDAgentSeen struct{ auth, path string }

// nodeIDNodes is the node registry a real BFF needs: one active node whose
// agent address is the test server, so the call goes over a real transport.
func nodeIDNodes(addr string) proxyNodes {
	return proxyNodes{
		inventoryTestNodes: inventoryTestNodes{
			views: map[string]nodehub.NodeView{
				"n1": {ID: "n1", Name: "web-1", Status: "online", Presence: "online", Lifecycle: "active"},
			},
			addrs: map[string]string{"n1": addr},
		},
		home: "n1", hasHome: true,
	}
}

// TestReadOnlyReadProxiesClientJWT is the P5b acceptance shape: a generic node
// read (Redis and Logs) reaches the agent with a signed client JWT that names
// node n1, and the panel still forwards the agent's answer untouched.
func TestReadOnlyReadProxiesClientJWT(t *testing.T) {
	var seen nodeIDAgentSeen
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.auth = r.Header.Get("Authorization")
		seen.path = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"node_id":"n1"}}`))
	}))
	defer srv.Close()

	key, err := panelkey.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatalf("load panel key: %v", err)
	}
	// The static token file is deliberately absent: read-only mode must never
	// read it, which is what makes the JWT below the only possible credential.
	client := bff.New(filepath.Join(t.TempDir(), "absent.token"), discardLogger())
	client.SetReadOnly("pc_test-panel", []string{"*:read"})
	client.SetSigner(key)

	h := New(Options{
		Logger:  discardLogger(),
		DevMode: true,
		Nodes:   nodeIDNodes(srv.URL),
		BFF:     client,
	})

	cases := []struct{ name, panelPath, agentPath string }{
		{"redis", "/api/nodes/n1/v1/redis/info?section=memory", "/v1/redis/info"},
		{"logs", "/api/nodes/n1/v1/logs?source=syslog&lines=100", "/v1/logs"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen = nodeIDAgentSeen{}
			rec := doProxy(t, h, http.MethodGet, tc.panelPath, nil)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if seen.path != tc.agentPath {
				t.Fatalf("agent path = %q, want %q", seen.path, tc.agentPath)
			}
			checkReadOnlyJWT(t, key, seen.auth)
		})
	}
}

// checkReadOnlyJWT verifies that auth is a short-lived client JWT for node n1
// carrying the read-only panel's client id and its *:read scope.
func checkReadOnlyJWT(t *testing.T, key *panelkey.Key, auth string) {
	t.Helper()
	const prefix = "Bearer "
	if !strings.HasPrefix(auth, prefix) {
		t.Fatalf("authorization = %q, want a Bearer token", auth)
	}
	claims, err := clientjwt.Verify(key.PublicKey(), strings.TrimPrefix(auth, prefix),
		clientjwt.VerifyOptions{
			Now: time.Now(), Audience: "agent:n1", NodeID: "n1", RequiredScope: "*:read",
		})
	if err != nil {
		t.Fatalf("verify client jwt: %v", err)
	}
	if claims.Issuer != "saopanel" || claims.Audience != "agent:n1" || claims.NodeID != "n1" {
		t.Fatalf("issuer/audience/node = %q/%q/%q", claims.Issuer, claims.Audience, claims.NodeID)
	}
	if claims.ClientID != "pc_test-panel" || claims.Role != "reader" {
		t.Fatalf("client_id/role = %q/%q", claims.ClientID, claims.Role)
	}
}

// TestAgentProxyRequestsCarryNodeID pins the PanelRequest.NodeID field on all
// three transport shapes: a buffered read, a buffered write and a stream. A
// missing value there is a read-only panel that cannot prove its target.
func TestAgentProxyRequestsCarryNodeID(t *testing.T) {
	t.Run("read", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
		h := newInventoryHandler(newProxyNodes(), client)
		if rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/redis/info", nil); rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		if client.req.NodeID != "n1" {
			t.Fatalf("read node id = %q, want n1", client.req.NodeID)
		}
	})

	t.Run("write", func(t *testing.T) {
		client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doAgentWriteAs(t, h, "alice", http.MethodPut,
			"/api/v1/files/content?path=%2Fsrv%2Fapp.txt", `{"path":"/srv/app","content":"x"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		if client.req.NodeID != "n1" {
			t.Fatalf("write node id = %q, want n1", client.req.NodeID)
		}
	})

	t.Run("stream", func(t *testing.T) {
		client := &streamBFF{resp: sseResponse(http.StatusOK, "")}
		h := newInventoryHandler(newProxyNodes(), client)
		rec := doProxy(t, h, http.MethodGet, "/api/nodes/n1/v1/logs/tail/stream?source=syslog", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
		}
		if client.req.NodeID != "n1" {
			t.Fatalf("stream node id = %q, want n1", client.req.NodeID)
		}
	})
}

// discardLogger is the silent logger the proxy tests use.
func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
