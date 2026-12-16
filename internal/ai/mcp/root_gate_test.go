package mcp

// H-1 and M-6 at the MCP entry: the P9-5 files/site tools are root surfaces,
// so every non-admin principal must get 403, and a tool missing from the
// skills-filtered catalogue must be refused even when it is registered.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// rootSurfaceServer registers the two root tool namespaces the P9 file
// manager and site executor publish, and counts executions so a refused call
// is proven never to run.
func rootSurfaceServer(t *testing.T) (*Server, *int) {
	t.Helper()
	reg := registry.New()
	calls := 0
	read := func(context.Context, json.RawMessage) (any, error) {
		calls++
		return map[string]any{"content": "root"}, nil
	}
	write := func(context.Context, json.RawMessage) (any, error) {
		calls++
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
	srv := &Server{
		Registry:   reg,
		Dispatcher: invoke.NewDispatcher(reg, nil, nil, nil),
		Tools: func() ([]aitools.Tool, error) {
			return aitools.List(reg, nil)
		},
	}
	return srv, &calls
}

func TestToolsCallRootSurfaceRequiresAdmin(t *testing.T) {
	cases := []struct {
		name   string
		role   string
		apiKey bool
		tool   string
		status int
		code   string
	}{
		{"viewer files.read", "viewer", false, "files.read", http.StatusForbidden, "permission_denied"},
		{"viewer files.extract", "viewer", false, "files.extract", http.StatusForbidden, "permission_denied"},
		{"operator files.read", "operator", false, "files.read", http.StatusForbidden, "permission_denied"},
		{"operator files.extract", "operator", false, "files.extract", http.StatusForbidden, "permission_denied"},
		{"operator site.create", "operator", false, "site.create", http.StatusForbidden, "permission_denied"},
		{"viewer key files.read", "viewer", true, "files.read", http.StatusForbidden, "permission_denied"},
		{"admin files.read", "admin", false, "files.read", http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := rootSurfaceServer(t)
			body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` +
				tc.tool + `","arguments":{}}}`
			status, out, raw := postAs(t, srv, body,
				approval.Principal{Actor: "tester", Role: tc.role, APIKey: tc.apiKey})
			if status != tc.status {
				t.Fatalf("status = %d, want %d (%s)", status, tc.status, raw)
			}
			if tc.code == "" {
				if *calls != 1 || !strings.Contains(raw, `"isError":false`) {
					t.Fatalf("admin call did not run: calls=%d body=%s", *calls, raw)
				}
				return
			}
			if *calls != 0 {
				t.Fatalf("refused call executed the tool: calls=%d body=%s", *calls, raw)
			}
			result, _ := out["result"].(map[string]any)
			if isErr, _ := result["isError"].(bool); !isErr {
				t.Fatalf("result is not an error: %s", raw)
			}
			if code, _ := result["code"].(string); code != tc.code {
				t.Fatalf("code = %q, want %q (%s)", code, tc.code, raw)
			}
		})
	}
}

func TestToolsListHidesRootSurfacesFromOperators(t *testing.T) {
	srv, _ := rootSurfaceServer(t)
	status, _, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		approval.Principal{Actor: "tester", Role: "operator"})
	if status != http.StatusOK {
		t.Fatalf("tools/list status = %d", status)
	}
	if strings.Contains(raw, "files.read") || strings.Contains(raw, "site.create") {
		t.Fatalf("operator catalogue still advertises root tools: %s", raw)
	}
}

// TestToolsCallRejectsDisabledSkill pins M-6: a tool the AI module no longer
// publishes (disabled skill, or a module the operator turned off) must not run
// through tools/call, and must not mint an approval either.
func TestToolsCallRejectsDisabledSkill(t *testing.T) {
	srv, mod, appr := testServer(t)
	srv.Tools = func() ([]aitools.Tool, error) {
		return []aitools.Tool{{Name: "demo.read", Desc: "read"}}, nil
	}

	status, out, raw := post(t, srv, `{"jsonrpc":"2.0","id":7,"method":"tools/call",
		"params":{"name":"demo.write","arguments":{"value":"x"}}}`)
	if status != http.StatusOK {
		t.Fatalf("disabled write status = %d (%s)", status, raw)
	}
	result, _ := out["result"].(map[string]any)
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Fatalf("disabled skill was not refused: %s", raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("disabled skill executed: wrote=%d", mod.wrote)
	}
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("disabled skill minted approvals = %d err=%v", len(list), err)
	}

	// The tools the catalogue still publishes keep working.
	status, _, raw = post(t, srv, `{"jsonrpc":"2.0","id":8,"method":"tools/call",
		"params":{"name":"demo.read","arguments":{}}}`)
	if status != http.StatusOK || !strings.Contains(raw, `\"ok\":true`) {
		t.Fatalf("enabled read = %d %s", status, raw)
	}
}
