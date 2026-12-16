package agentcore

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// apiTestToken is a 32-byte hex value written to a fresh 0600 file per test; it
// is a fixture, not a credential.
const apiTestToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

var apiTestNow = time.Date(2026, 12, 4, 7, 0, 0, 0, time.UTC)

// apiTestClock is a movable clock: startedAt is captured at construction, then
// the test advances it to pin uptime_sec.
type apiTestClock struct{ at time.Time }

func (c *apiTestClock) Now() time.Time { return c.at }

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// writeTokenFile creates a 0600 token file in a fresh directory.
func writeTokenFile(t *testing.T, token string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "api.token")
	if err := os.WriteFile(path, []byte(token+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// newTestAPIServer builds a server without binding: ServeHTTP is exercised
// through httptest.NewRecorder, which is the whole handler path.
//
// The approval gate is off: these fixtures are about routing, auth and the
// pipeline. api_approval_test.go builds its own server with a real DB and a
// real panel key instead of weakening this one.
func newTestAPIServer(t *testing.T, o APIOptions) (*APIServer, *apiTestClock) {
	t.Helper()
	o.DisableApproval = true
	clock := &apiTestClock{at: apiTestNow}
	if o.TokenFile == "" {
		o.TokenFile = writeTokenFile(t, apiTestToken, 0o600)
	}
	if o.Now == nil {
		o.Now = clock.Now
	}
	if o.Logger == nil {
		o.Logger = discardLogger()
	}
	a := &Agent{opts: Options{Version: "0.2.0"}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, o)
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s, clock
}

// jsonBytes marshals a request body for the write endpoints.
func jsonBytes(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return raw
}

func apiDo(t *testing.T, s *APIServer, method, path, token, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if requestID != "" {
		req.Header.Set("X-Request-Id", requestID)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func envelopeOf(t *testing.T, rec *httptest.ResponseRecorder) agentapi.Envelope {
	t.Helper()
	var env agentapi.Envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("body is not an envelope: %v (%s)", err, rec.Body.String())
	}
	return env
}

// dataAs re-decodes the envelope's data into the concrete type. Envelope.Data is
// an interface, so a handler returning the wrong shape must fail loudly.
func dataAs[T any](t *testing.T, env agentapi.Envelope) T {
	t.Helper()
	raw, err := json.Marshal(env.Data)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("data is not the expected shape: %v", err)
	}
	return out
}

func TestAPIHealthOK(t *testing.T) {
	s, clock := newTestAPIServer(t, APIOptions{})
	clock.at = apiTestNow.Add(90 * time.Second)

	rec := apiDo(t, s, http.MethodGet, apiPathHealth, apiTestToken, "req_client_0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("X-Request-Id"); got != "req_client_0001" {
		t.Fatalf("X-Request-Id = %q, want the client's id", got)
	}
	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil || env.RequestID != "req_client_0001" {
		t.Fatalf("envelope = %+v", env)
	}
	h := dataAs[agentapi.Health](t, env)
	if h.Status != "ok" || h.NodeID != "n_test" || h.AgentVersion != "0.2.0" {
		t.Fatalf("health = %+v", h)
	}
	if h.ProtocolVersion != protocol.Version {
		t.Fatalf("protocol_version = %d, want %d", h.ProtocolVersion, protocol.Version)
	}
	if h.UptimeSec != 90 {
		t.Fatalf("uptime_sec = %d, want 90", h.UptimeSec)
	}
	if !h.StartedAt.Equal(apiTestNow) {
		t.Fatalf("started_at = %v, want %v", h.StartedAt, apiTestNow)
	}
}

func TestAPIHealthGeneratesRequestID(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathHealth, apiTestToken, "")
	rid := rec.Header().Get("X-Request-Id")
	if !strings.HasPrefix(rid, "req_") || len(rid) != len("req_")+16 {
		t.Fatalf("generated request id = %q", rid)
	}
	if env := envelopeOf(t, rec); env.RequestID != rid {
		t.Fatalf("envelope request_id = %q, header = %q", env.RequestID, rid)
	}
}

func TestAPIMethodNotAllowed(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		t.Run(method, func(t *testing.T) {
			rec := apiDo(t, s, method, apiPathHealth, apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405", rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodGet {
				t.Fatalf("Allow = %q", got)
			}
			if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "method_not_allowed" {
				t.Fatalf("envelope = %+v", env)
			}
		})
	}
}

func TestAPIUnknownPathIsJSON(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, "/v1/nope", apiTestToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q", ct)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "not_found" {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestAPIStartAndShutdown(t *testing.T) {
	tokenPath := writeTokenFile(t, apiTestToken, 0o600)
	s, err := NewAPIServer(&Agent{opts: Options{Version: "0.2.0"}, id: "n_live"},
		APIOptions{Listen: "127.0.0.1:0", TokenFile: tokenPath, Logger: discardLogger()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	addr := s.Addr()
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("addr = %q, want a loopback listener", addr)
	}

	req, err := http.NewRequest(http.MethodGet, "http://"+addr+apiPathHealth, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("the listener must be closed after Shutdown")
	}
}

func TestAPIRefusesNonLoopback(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:7443", "[::]:7443", ":7443", "192.168.1.5:7443"} {
		t.Run(addr, func(t *testing.T) {
			_, err := NewAPIServer(&Agent{id: "n_x"}, APIOptions{
				Listen: addr, TokenFile: writeTokenFile(t, apiTestToken, 0o600), Logger: discardLogger(),
			})
			if err == nil {
				t.Fatalf("listen %q must be refused", addr)
			}
			if !strings.Contains(err.Error(), "loopback") {
				t.Fatalf("error should name the reason: %v", err)
			}
		})
	}
}
