package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/internal/bff"
	"saopanel/internal/dockerctl"
)

// TestAgentDockerWriteTimeouts pins the panel budget of every allowed
// container write. The BFF's 5s default is shorter than Docker's 10s SIGTERM
// grace, so a stop (and every other daemon call) must name its own timeout:
// the four item writes take dockerctl.Timeout(verb) plus the 5s margin the
// agent's wrapper already adds, so the number follows dockerctl's table
// (start 30s / stop 60s / restart 90s) instead of drifting; create and remove
// have their own agent budgets, and the async host installer a fixed long one.
func TestAgentDockerWriteTimeouts(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		want                     time.Duration
	}{
		{"host install", http.MethodPost, "/api/v1/docker/host/install",
			`{"confirm":"install"}`, 120 * time.Second},
		{"create", http.MethodPost, "/api/v1/containers",
			`{"image":"nginx:alpine","name":"web-1"}`, 65 * time.Second},
		{"start", http.MethodPost, "/api/v1/containers/web-1/start", "",
			dockerctl.Timeout("start") + dockerAgentWriteMargin},
		{"stop", http.MethodPost, "/api/v1/containers/web-1/stop", "",
			dockerctl.Timeout("stop") + dockerAgentWriteMargin},
		{"restart", http.MethodPost, "/api/v1/containers/web-1/restart", "",
			dockerctl.Timeout("restart") + dockerAgentWriteMargin},
		{"rename", http.MethodPost, "/api/v1/containers/web-1/rename",
			`{"name":"web-2"}`, dockerctl.Timeout("rename") + dockerAgentWriteMargin},
		{"remove", http.MethodDelete, "/api/v1/containers/web-1?confirm=web-1", "",
			95 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", tc.method, tc.path, tc.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Timeout != tc.want {
				t.Fatalf("timeout = %s, want %s", client.req.Timeout, tc.want)
			}
			if client.req.Timeout <= bff.DefaultTimeout {
				t.Fatalf("timeout = %s, must outlast the %s default",
					client.req.Timeout, bff.DefaultTimeout)
			}
		})
	}
}

// TestAgentDockerStopOutlivesDefaultBudget reproduces the real-Docker 504: an
// agent that needs longer than the BFF's 5s default to finish Docker's stop
// grace must answer normally. The stop route's own budget
// (dockerctl.Timeout("stop") plus the margin) is under test, so a regression
// back to the default fails here with the same 504 that was seen against
// Docker.
func TestAgentDockerStopOutlivesDefaultBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the 5s BFF default budget")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(bff.DefaultTimeout + 300*time.Millisecond)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`{"ok":true,"data":{"id":"web-1","action":"stop"}}`))
	}))
	defer srv.Close()

	client, _ := newSignedWriteClient(t)
	nodes := newProxyNodes()
	nodes.addrs = map[string]string{"n1": srv.URL}
	h := newInventoryHandler(nodes, client)

	start := time.Now()
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost, "/api/v1/containers/web-1/stop", "")
	elapsed := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (stop budget must outlast the 5s default): %s",
			rec.Code, rec.Body.String())
	}
	if elapsed <= bff.DefaultTimeout {
		t.Fatalf("elapsed = %s, the delayed agent did not run past the default budget", elapsed)
	}
}
