package api

// P4b-4 tests for the BFF's signed-index refresh write
// (POST /api/v1/apps/index/refresh). They live beside the lifecycle tests but in
// their own file: nodes_apps_test.go is at the architecture budget (lintarch
// rule 8), and the refresh is a different agent route with a different approval
// tool, so its pins belong together.

import (
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

// agentAppIndexStatusBody is what the agent answers for a refresh: the index
// status only. The panel forwards it untouched, so the test pins byte equality
// rather than a re-encoding it could silently normalise.
const agentAppIndexStatusBody = `{"ok":true,"data":{"configured":true,"mode":"signed",` +
	`"source":"https://apps.example.test/index.json","generated_at":"2026-12-01T09:00:00Z",` +
	`"last_refresh_at":"2026-12-01T10:00:00Z","last_error":"","manifest_count":2,"cached":true}}`

// TestAgentAppsIndexRefresh covers the one app write that is not a lifecycle
// action. It must reach the exact agent path, carry the agent's refresh tool
// (appstore.index, risk=write) — not an app action's — with the panel-minted
// approval and the empty body, and pass a 200 through without inventing a job
// Location. Both address shapes are checked: a refresh on an explicit node must
// not read that node's session default.
func TestAgentAppsIndexRefresh(t *testing.T) {
	for _, path := range []string{
		"/api/v1/apps/index/refresh",
		"/api/nodes/n1/v1/apps/index/refresh",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(agentAppIndexStatusBody),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAppWrite(t, h, path, "", map[string]string{
				"X-Approval-Token": "browser-token",
				"Cookie":           "saopanel_session=secret",
				"Origin":           "https://panel.example",
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 1 {
				t.Fatalf("bff calls = %d, want 1", client.calls)
			}
			if client.req.Method != http.MethodPost || client.req.Path != agentAppsIndexRefreshPath ||
				client.req.Timeout != agentAppIndexRefreshTimeout || client.req.Timeout <= bff.DefaultTimeout {
				t.Fatalf("request = %s %s timeout=%s", client.req.Method, client.req.Path, client.req.Timeout)
			}
			if got := string(client.req.BodyBytes); got != "" {
				t.Fatalf("body bytes = %q, want an empty body", got)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != agentAppsIndexTool || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v, want tool %q write n1/alice", ap, agentAppsIndexTool)
			}
			if ap.Tool != "appstore.index" {
				t.Fatalf("tool = %q, want the §9.3 wire id", ap.Tool)
			}
			if got := client.req.Header.Get("X-Approval-Token"); got != "" {
				t.Fatalf("browser approval header forwarded: %q", got)
			}
			for _, name := range []string{"Cookie", "Origin"} {
				if v := client.req.Header.Get(name); v != "" {
					t.Fatalf("%s forwarded to the agent: %q", name, v)
				}
			}
			// A refresh is synchronous: no job id, so no panel Location.
			if got := rec.Header().Get("Location"); got != "" {
				t.Fatalf("Location = %q, want none for a synchronous refresh", got)
			}
			if rec.Body.String() != agentAppIndexStatusBody {
				t.Fatalf("body = %q", rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
				t.Fatalf("content-type = %q", got)
			}
		})
	}
}

// TestAgentAppsIndexRefreshNotAnAction keeps the reserved segment exact: only
// "index/refresh" is the refresh. A deeper or differently spelled path under
// "index" must not mint appstore.index for something the agent does not serve.
func TestAgentAppsIndexRefreshNotAnAction(t *testing.T) {
	for _, path := range []string{
		"/api/v1/apps/index",
		"/api/v1/apps/index/",
		"/api/v1/apps/index/refresh/",
		"/api/v1/apps/index/refresh/extra",
		"/api/v1/apps/index/refresh%2Fextra",
		"/api/v1/apps/%2E%2E/refresh",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAppWrite(t, h, path, "", nil)
			if rec.Code == http.StatusOK || rec.Code == http.StatusAccepted {
				t.Fatalf("status = %d, want a refusal: %s", rec.Code, rec.Body.String())
			}
			if client.calls != 0 {
				t.Fatalf("bff calls = %d, want 0", client.calls)
			}
			if client.req.Approval != nil && client.req.Approval.Tool == agentAppsIndexTool {
				t.Fatal("an unsupported path minted the index refresh tool")
			}
		})
	}
}
