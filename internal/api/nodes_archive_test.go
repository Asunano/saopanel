package api

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// P2b-4: the panel proxies compress/extract exactly like the other file
// writes. The route table names the approval tool, and the BFF must carry the
// browser body bytes unchanged so the signed hash still matches at the agent.

func TestAgentArchiveWriteRoutes(t *testing.T) {
	cases := []struct {
		name, path, tool, body string
	}{
		{
			name: "compress", path: "/api/v1/files/compress", tool: "files.compress",
			body: `{"paths":["/srv/site"],"dest":"/srv/site.zip","format":"zip"}`,
		},
		{
			name: "explicit node compress", path: "/api/nodes/n1/v1/files/compress", tool: "files.compress",
			body: `{"paths":["/srv/site"],"dest":"/srv/site.zip","format":"zip"}`,
		},
		{
			name: "extract", path: "/api/v1/files/extract", tool: "files.extract",
			body: `{"path":"/srv/site.zip","dest":"/srv/out"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"snapshot_id":"s1"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost {
				t.Fatalf("method = %q", client.req.Method)
			}
			wantPath := "/v1/files/compress"
			if tc.tool == "files.extract" {
				wantPath = "/v1/files/extract"
			}
			if client.req.Path != wantPath {
				t.Fatalf("agent path = %q, want %q", client.req.Path, wantPath)
			}
			if string(client.req.BodyBytes) != tc.body {
				t.Fatalf("body = %q, want %q", client.req.BodyBytes, tc.body)
			}
			if client.req.Body != nil {
				t.Fatal("write used Body; the approval hash binds BodyBytes")
			}
			checkWriteApproval(t, client, tc.tool)
			if ap := client.req.Approval; ap == nil || ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
		})
	}
}

func TestAgentArchiveStatusPassthrough(t *testing.T) {
	cases := []struct {
		name   string
		path   string
		status int
		body   string
	}{
		{
			name: "unsafe archive", path: "/api/v1/files/extract",
			status: http.StatusUnprocessableEntity,
			body:   `{"ok":false,"error":{"code":"extract_invalid"}}`,
		},
		{
			name: "target exists", path: "/api/v1/files/extract",
			status: http.StatusConflict,
			body:   `{"ok":false,"error":{"code":"extract_target_exists"}}`,
		},
		{
			name: "compress denied", path: "/api/v1/files/compress",
			status: http.StatusForbidden,
			body:   `{"ok":false,"error":{"code":"path_denied"}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      tc.status,
				Body:        []byte(tc.body),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWrite(t, h, http.MethodPost, tc.path, "{}",
				map[string]string{"Idempotency-Key": "idem-archive-bff"})
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			if rec.Body.String() != tc.body {
				t.Fatalf("body = %q, want %q", rec.Body.String(), tc.body)
			}
			if got := client.req.Header.Get("Idempotency-Key"); got != "idem-archive-bff" {
				t.Fatalf("Idempotency-Key = %q", got)
			}
		})
	}
}

func TestAgentArchiveRejectsUnknownPath(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/files/archive", "{}", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405: %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != "method_not_allowed" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}
