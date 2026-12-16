package agentcore

// The capture's ResponseController seam (AG-4). A handler that raises its write
// deadline must still reach the connection while its response is captured, so a
// keyed write longer than the server's WriteTimeout answers like a keyless one.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// slowDockerManager answers after delay, ignoring the context.
type slowDockerManager struct {
	delay time.Duration
	calls int
}

func (m *slowDockerManager) Do(_ context.Context, req protocol.DockerManageRequest) (any, error) {
	m.calls++
	time.Sleep(m.delay)
	return protocol.DockerContainerAction{ID: "web", Name: "web", Action: req.Action}, nil
}

func TestIdemCaptureUnwrapsToTheRealWriter(t *testing.T) {
	base := httptest.NewRecorder()
	if got := newIdemCapture(base).Unwrap(); got != http.ResponseWriter(base) {
		t.Fatalf("Unwrap = %v, want the base writer", got)
	}
	if got := newIdemCapture().Unwrap(); got != nil {
		t.Fatalf("Unwrap without a base = %v, want nil", got)
	}
}

func TestIdempotentWriteKeepsWriteDeadline(t *testing.T) {
	fx := newIdemFixture(t)
	mgr := &slowDockerManager{delay: 600 * time.Millisecond}
	fx.s.docker = mgr
	srv := httptest.NewUnstartedServer(fx.s)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	defer srv.Close()
	// A fresh connection per call: no transport retry may hide a cut response.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

	for _, key := range []string{"", "deadline-key-1"} {
		req, err := http.NewRequest(http.MethodPost, srv.URL+apiPathContainers+"/web/stop", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+apiTestToken)
		if key != "" {
			req.Header.Set(apiIdemHeader, key)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("Idempotency-Key %q: %v (the captured write lost its deadline)", key, err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Idempotency-Key %q: status = %d", key, resp.StatusCode)
		}
	}
	if mgr.calls != 2 {
		t.Fatalf("manager calls = %d, want the keyless and the keyed write", mgr.calls)
	}
	if n := fx.count(t); n != 1 {
		t.Fatalf("idempotency rows = %d, want the keyed write only", n)
	}
}
