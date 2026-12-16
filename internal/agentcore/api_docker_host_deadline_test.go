package agentcore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// hostDeadlineRecorder records the write deadline a handler asks for. The real
// server would answer with the connection's deadline; this one only proves
// that the host writes raise it.
type hostDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
	set      bool
}

func (d *hostDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	d.deadline, d.set = deadline, true
	return nil
}

// The agent's server writes with a 30s timeout. A service verb, a mirror
// restart and a package purge all take longer, so each host write must raise
// the deadline to at least its own budget before the handler runs.
func TestAPIDockerHostWritesExtendWriteDeadline(t *testing.T) {
	cases := []struct {
		method, path, body string
		min                time.Duration
	}{
		{http.MethodPost, apiPathDockerHostInstall, `{"confirm":"install"}`, 60 * time.Second},
		{http.MethodPut, apiPathDockerHostMirror, `{"registry_mirrors":[]}`, 120 * time.Second},
		{http.MethodPost, apiPathDockerHostService,
			`{"service_action":"start","confirm":"START DOCKER"}`, 120 * time.Second},
		{http.MethodPost, apiPathDockerHostUninstall,
			`{"confirm":"UNINSTALL DOCKER","keep_data":true}`, 360 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			s := newDockerHTTPTestServer(t, &apiDockerManager{data: protocol.DockerHostStatus{}})
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+apiTestToken)
			rec := &hostDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
			s.ServeHTTP(rec, req)
			if rec.Code >= 400 {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if !rec.set {
				t.Fatal("the route kept the server's 30s write timeout")
			}
			if got := time.Until(rec.deadline); got < tc.min {
				t.Fatalf("write deadline = %v, want at least %v", got, tc.min)
			}
		})
	}
}
