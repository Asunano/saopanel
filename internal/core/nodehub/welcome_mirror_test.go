package nodehub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestWelcomeCarriesMirrorMode pins the additive Welcome field: the default is
// auto (including an old/empty option), and a configured mode is sent verbatim
// after normalization.
func TestWelcomeCarriesMirrorMode(t *testing.T) {
	_, defaultSrv := testHub(t, newClock(time.Now()))
	conn, welcome := dialNode(t, defaultSrv, "node-auto", "web-auto")
	conn.Close()
	if welcome.MirrorMode != "auto" {
		t.Fatalf("default welcome mirror_mode = %q, want auto", welcome.MirrorMode)
	}

	cases := []struct {
		name, option, want string
	}{
		{"direct", "direct", "direct"},
		{"mirror", " MIRROR ", "mirror"},
		{"invalid falls back", "bogus", "auto"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := New(Options{
				Logger: testLogger(), Token: "secret",
				Heartbeat: 200 * time.Millisecond, OfflineAfter: 30 * time.Second,
				MirrorMode: tc.option, Now: newClock(time.Now()).Now,
			})
			srv := httptest.NewServer(http.HandlerFunc(hub.HandleWS))
			defer srv.Close()
			conn, welcome := dialNode(t, srv, "node-mirror", "web-mirror")
			defer conn.Close()
			if welcome.MirrorMode != tc.want {
				t.Fatalf("welcome mirror_mode = %q, want %q", welcome.MirrorMode, tc.want)
			}
		})
	}
}
