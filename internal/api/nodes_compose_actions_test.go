package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// TestAgentComposeActions pins the four update routes added by P10 T2: verb,
// approval tool/risk and the per-route budget. Pull and rebuild run the CLI for
// minutes, so a global 2m budget would hide a timeout the agent already treats
// as its own ceiling.
func TestAgentComposeActions(t *testing.T) {
	cases := []struct {
		verb    string
		tool    string
		risk    string
		timeout time.Duration
		query   string
	}{
		{"pull", "docker.compose", "write",
			dockerctl.Timeout(protocol.DockerActionComposePull) + dockerAgentWriteMargin, ""},
		{"restart", "docker.compose", "write",
			dockerctl.Timeout(protocol.DockerActionComposeRestart) + dockerAgentWriteMargin, ""},
		{"backup", "docker.compose", "write",
			dockerctl.Timeout(protocol.DockerActionComposeBackup) + dockerAgentWriteMargin, ""},
		{"rebuild", "docker.compose.rebuild", "destructive",
			dockerctl.Timeout(protocol.DockerActionComposeRebuild) + dockerAgentWriteMargin, "?confirm=shop"},
	}
	for _, tc := range cases {
		t.Run(tc.verb, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"shop"}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			path := "/api/v1/compose/shop/" + tc.verb + tc.query
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Path != "/v1/compose/shop/"+tc.verb {
				t.Fatalf("path = %q", client.req.Path)
			}
			wantQuery := strings.TrimPrefix(tc.query, "?")
			if client.req.RawQuery != wantQuery {
				t.Fatalf("query = %q, want %q", client.req.RawQuery, wantQuery)
			}
			if client.req.Timeout != tc.timeout {
				t.Fatalf("timeout = %v, want %v", client.req.Timeout, tc.timeout)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != tc.tool || ap.Risk != tc.risk {
				t.Fatalf("approval = %+v", ap)
			}
		})
	}
}
