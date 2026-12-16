package api

// H-1 at the panel entry: files.* and site.* are root surfaces (the agent runs
// the file tools with FullRoot), so /api/invoke and /api/nodes/{id}/invoke must
// refuse viewer and operator before the tool runs. The same module gate lives
// in auth.CanTool, which MCP and the invoke dispatcher share.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// rootGateHandler wires the real dispatcher, so the role decision is the one
// production takes rather than a test stub's.
func rootGateHandler(t *testing.T) http.Handler {
	t.Helper()
	reg := registry.New()
	read := func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"content": "root"}, nil
	}
	write := func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"ok": true}, nil
	}
	if err := reg.RegisterToolProvider("files",
		tool.Tool{Name: "files.read", Risk: tool.RiskRead, Call: read},
		tool.Tool{Name: "files.extract", Risk: tool.RiskWrite, Call: write},
	); err != nil {
		t.Fatalf("register files: %v", err)
	}
	if err := reg.RegisterToolProvider("site",
		tool.Tool{Name: "site.create", Risk: tool.RiskWrite, Call: write},
	); err != nil {
		t.Fatalf("register site: %v", err)
	}
	return invokeTestHandler(
		invoke.NewDispatcher(reg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil),
		[]nodehub.NodeView{{ID: "n1", Status: "online"}},
	)
}

func postInvokeAs(t *testing.T, h http.Handler, path, body, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "tester", Role: role}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestInvokeRootSurfacesRequireAdmin(t *testing.T) {
	h := rootGateHandler(t)
	body := func(toolName string) string {
		return `{"tool":` + quote(toolName) + `,"args":{}}`
	}
	cases := []struct {
		name   string
		path   string
		tool   string
		role   string
		status int
	}{
		{"viewer files.read", "/api/invoke", "files.read", "viewer", http.StatusForbidden},
		{"viewer files.extract", "/api/invoke", "files.extract", "viewer", http.StatusForbidden},
		{"operator files.read", "/api/invoke", "files.read", "operator", http.StatusForbidden},
		{"operator files.extract", "/api/invoke", "files.extract", "operator", http.StatusForbidden},
		{"operator site.create", "/api/invoke", "site.create", "operator", http.StatusForbidden},
		{"viewer site.create", "/api/invoke", "site.create", "viewer", http.StatusForbidden},
		// The path-addressed entry is the same dispatcher and the same gate.
		{"node viewer files.read", "/api/nodes/n1/invoke", "files.read", "viewer", http.StatusForbidden},
		{"node operator site.create", "/api/nodes/n1/invoke", "site.create", "operator", http.StatusForbidden},
		{"admin files.read", "/api/invoke", "files.read", "admin", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postInvokeAs(t, h, tc.path, body(tc.tool), tc.role)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
			var env invoke.Envelope
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if tc.status == http.StatusForbidden {
				if env.Error == nil || env.Error.Code != invoke.CodePermissionDenied {
					t.Fatalf("envelope = %+v, want %s", env, invoke.CodePermissionDenied)
				}
				return
			}
			if !env.OK {
				t.Fatalf("admin call = %+v", env)
			}
		})
	}
}

func quote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
