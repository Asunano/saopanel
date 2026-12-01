package api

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
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

type invokeCapture struct {
	node   string
	tool   string
	env    invoke.Envelope
	status int
	calls  int
}

func (c *invokeCapture) Invoke(ctx context.Context, req invoke.Request) (invoke.Envelope, int) {
	c.calls++
	c.tool = req.Tool
	c.node, _ = nodehub.NodeIDFromContext(ctx)
	return c.env, c.status
}

func invokeTestHandler(inv Invoker, nodes []nodehub.NodeView) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Invoker: inv,
		Nodes:   fakeNodes{list: nodes},
	})
}

func postInvoke(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), userKey{},
		auth.User{Username: "alice", Role: "admin"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestInvokeSelectsBodyNode(t *testing.T) {
	inv := &invokeCapture{env: invoke.Envelope{OK: true, Meta: invoke.Meta{Tool: "host.info"}}, status: 200}
	h := invokeTestHandler(inv, []nodehub.NodeView{
		{ID: "n1", Status: "online"},
		{ID: "n2", Status: "online"},
	})
	rec := postInvoke(t, h, "/api/invoke", `{"tool":"host.info","node_id":"n1"}`)
	if rec.Code != http.StatusOK || inv.node != "n1" || inv.calls != 1 {
		t.Fatalf("status=%d node=%q calls=%d body=%s", rec.Code, inv.node, inv.calls, rec.Body)
	}
}

func TestInvokePathNodeAndMismatch(t *testing.T) {
	inv := &invokeCapture{env: invoke.Envelope{OK: true}, status: 200}
	h := invokeTestHandler(inv, []nodehub.NodeView{{ID: "n2", Status: "online"}})
	rec := postInvoke(t, h, "/api/nodes/n2/invoke", `{"tool":"host.info"}`)
	if rec.Code != http.StatusOK || inv.node != "n2" {
		t.Fatalf("path invoke: status=%d node=%q body=%s", rec.Code, inv.node, rec.Body)
	}

	rec = postInvoke(t, h, "/api/nodes/n2/invoke", `{"tool":"host.info","node_id":"n1"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatch status=%d, want 422", rec.Code)
	}
}

func TestInvokeSelectedNodePreflight(t *testing.T) {
	inv := &invokeCapture{env: invoke.Envelope{OK: true}, status: 200}
	h := invokeTestHandler(inv, []nodehub.NodeView{
		{ID: "online", Status: "online"},
		{ID: "offline", Status: "offline"},
	})
	cases := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"unknown", "/api/invoke", `{"tool":"host.info","node_id":"ghost"}`, 404, protocol.CodeNodeNotFound},
		{"offline", "/api/invoke", `{"tool":"host.info","node_id":"offline"}`, 409, invoke.CodeNodeOffline},
		{"wildcard", "/api/invoke", `{"tool":"host.info","node_id":"*"}`, 422, invoke.CodeArgsInvalid},
		{"invalid", "/api/invoke", `{"tool":"host.info","node_id":"-bad"}`, 422, invoke.CodeArgsInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postInvoke(t, h, tc.path, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status=%d, want %d body=%s", rec.Code, tc.status, rec.Body)
			}
			if tc.code != "" {
				var env invoke.Envelope
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatal(err)
				}
				if env.Error == nil || env.Error.Code != tc.code {
					t.Fatalf("envelope=%+v want code %q", env, tc.code)
				}
			}
		})
	}
	if inv.calls != 0 {
		t.Fatalf("invoker called %d times for rejected selectors", inv.calls)
	}
}

func TestInvokeWithoutNodeKeepsNearestBehavior(t *testing.T) {
	inv := &invokeCapture{env: invoke.Envelope{OK: true}, status: 200}
	h := invokeTestHandler(inv, []nodehub.NodeView{{ID: "n1", Status: "online"}})
	rec := postInvoke(t, h, "/api/invoke", `{"tool":"host.info"}`)
	if rec.Code != http.StatusOK || inv.node != "" {
		t.Fatalf("status=%d ctx node=%q", rec.Code, inv.node)
	}
}

func TestInvokeSelectedStatusOverridesRace(t *testing.T) {
	inv := &invokeCapture{env: invoke.Envelope{OK: false,
		Error: &invoke.Error{Code: invoke.CodeNodeOffline, Msg: "gone"}}, status: 500}
	h := invokeTestHandler(inv, []nodehub.NodeView{{ID: "n1", Status: "online"}})
	rec := postInvoke(t, h, "/api/invoke", `{"tool":"host.info","node_id":"n1"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
}

type auditCapture struct{ events chan audit.Event }

func (a auditCapture) Emit(_ context.Context, ev audit.Event) { a.events <- ev }

func TestInvokeAuditCarriesActorNodeAndResult(t *testing.T) {
	sink := auditCapture{events: make(chan audit.Event, 1)}
	audit.SetSink(sink)
	defer audit.SetSink(nil)

	inv := &invokeCapture{env: invoke.Envelope{OK: true, Meta: invoke.Meta{Module: "host"}}, status: 200}
	h := invokeTestHandler(inv, []nodehub.NodeView{{ID: "n1", Status: "online"}})
	rec := postInvoke(t, h, "/api/invoke", `{"tool":"host.info","node_id":"n1"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	ev := <-sink.events
	if ev.Actor != "alice" || ev.Tool != "host.info" || ev.Event != "invoke" {
		t.Fatalf("audit event=%+v", ev)
	}
	if ev.Extra["node_id"] != "n1" || ev.Extra["ok"] != true {
		t.Fatalf("audit extra=%+v", ev.Extra)
	}
}
