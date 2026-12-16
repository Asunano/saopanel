package agentcore

// P3d-3 tests for POST /v1/sites/{id}/probe. The target is the loopback
// address from the site's own listen port, so the fixture starts a real
// httptest server and stores its port in the row: nothing here can be faked by
// a test double, which is the point — the probe's job is to make a request.

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/pkg/agentapi"
)

// siteProbePath is the route under test for one site id.
func siteProbePath(id string) string {
	return apiPathSites + "/" + id + "/" + siteRouteProbe
}

// probeServerPort returns the loopback port an httptest server is bound to.
func probeServerPort(t *testing.T, srv *httptest.Server) int {
	t.Helper()
	addr, ok := srv.Listener.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("listener address = %T, want *net.TCPAddr", srv.Listener.Addr())
	}
	return addr.Port
}

// insertProbeSite stores one probe target: the live port and the primary domain
// the probe must send as Host.
func insertProbeSite(t *testing.T, fx *siteFixture, id, domain string, port int) {
	t.Helper()
	fx.insert(t, agentapi.Site{
		ID: id, Name: id, Domains: []string{domain},
		Root: "/opt/saopanel/www/" + id, Runtime: "static", Listen: port,
		ConfigVersion: 1, Version: 1,
		Template: "static", TemplateVersion: 1,
		CreatedAt: siteTestCreated, UpdatedAt: siteTestCreated,
	})
}

// TestAPISiteProbeOK pins the happy path: the probe reaches the loopback
// server, sends the site's primary domain as Host, and answers the status the
// site gave. The fixture records Host through a channel so the handler's
// goroutine and the test share no unsynchronised memory.
func TestAPISiteProbeOK(t *testing.T) {
	fx := newSiteFixture(t)
	hosts := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Errorf("probe path = %q, want /", r.URL.Path)
		}
		hosts <- r.Host
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	insertProbeSite(t, fx, "probe", "probe.example", probeServerPort(t, srv))

	rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("probe"), apiTestToken, "req_probe_0001")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	probe := dataAs[SiteProbe](t, envelopeOf(t, rec))
	if probe.Status != http.StatusOK || !probe.OK || probe.Error != "" {
		t.Fatalf("probe = %+v, want 200 ok", probe)
	}
	if probe.TookMS < 0 {
		t.Fatalf("took_ms = %d, want >= 0", probe.TookMS)
	}
	if got := <-hosts; got != "probe.example" {
		t.Fatalf("Host = %q, want probe.example", got)
	}
}

// TestAPISiteProbeNon2xx pins that a site's own failure is reported, not
// turned into an agent error: the endpoint answers 200 with the site's code and
// ok:false. The redirect case proves CheckRedirect = ErrUseLastResponse: the
// 302 is the answer and the target is never fetched.
func TestAPISiteProbeNon2xx(t *testing.T) {
	t.Run("503 from the site", func(t *testing.T) {
		fx := newSiteFixture(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		insertProbeSite(t, fx, "down", "down.example", probeServerPort(t, srv))

		rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("down"), apiTestToken, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want the agent to succeed (%s)", rec.Code, rec.Body)
		}
		probe := dataAs[SiteProbe](t, envelopeOf(t, rec))
		if probe.Status != http.StatusServiceUnavailable || probe.OK {
			t.Fatalf("probe = %+v, want 503 not ok", probe)
		}
		if probe.Error != "" {
			t.Fatalf("error = %q, want empty: the site answered", probe.Error)
		}
	})
	t.Run("302 is not followed", func(t *testing.T) {
		fx := newSiteFixture(t)
		paths := make(chan string, 2)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths <- r.URL.Path
			if r.URL.Path == "/next" {
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Redirect(w, r, "/next", http.StatusFound)
		}))
		defer srv.Close()
		insertProbeSite(t, fx, "redir", "redir.example", probeServerPort(t, srv))

		rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("redir"), apiTestToken, "")
		probe := dataAs[SiteProbe](t, envelopeOf(t, rec))
		if probe.Status != http.StatusFound {
			t.Fatalf("probe = %+v, want the 302 itself", probe)
		}
		if got := <-paths; got != "/" {
			t.Fatalf("first request path = %q, want /", got)
		}
		select {
		case p := <-paths:
			t.Fatalf("the redirect target was followed: %q", p)
		default:
		}
	})
}

// TestAPISiteProbeConnectionFailure pins the refused-connection answer: the
// endpoint is 200, the probe has no status, and the error names the reason.
func TestAPISiteProbeConnectionFailure(t *testing.T) {
	fx := newSiteFixture(t)
	// Bind and release a port so the probe is refused rather than hitting an
	// unrelated service.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("release port: %v", err)
	}
	insertProbeSite(t, fx, "offline", "offline.example", port)

	rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("offline"), apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	probe := dataAs[SiteProbe](t, envelopeOf(t, rec))
	if probe.Status != 0 || probe.OK || probe.Error == "" {
		t.Fatalf("probe = %+v, want no status, not ok and an error", probe)
	}
	if !strings.Contains(probe.Error, "connection refused") {
		t.Fatalf("error = %q, want the connection reason", probe.Error)
	}
}

// probeErrorCode decodes the envelope's error code; a body without one fails
// the test, because every failure path here must carry a code.
func probeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	env := envelopeOf(t, rec)
	if env.Error == nil {
		t.Fatalf("no error in envelope: %s", rec.Body)
	}
	return env.Error.Code
}

// TestAPISiteProbeDomainRequired pins the 422: a site with no domain has no
// Host header to send, and a probe against a guess would answer for a site that
// does not exist. The fixture's beta row has an empty domain list.
func TestAPISiteProbeDomainRequired(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("beta"), apiTestToken, "")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
	}
	if code := probeErrorCode(t, rec); code != "domain_required" {
		t.Fatalf("code = %q, want domain_required", code)
	}
}

func TestAPISiteProbeNotFound(t *testing.T) {
	fx := newSiteFixture(t)
	rec := apiDo(t, fx.s, http.MethodPost, siteProbePath("nope"), apiTestToken, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (%s)", rec.Code, rec.Body)
	}
	if code := probeErrorCode(t, rec); code != "site_not_found" {
		t.Fatalf("code = %q, want site_not_found", code)
	}
}

// TestAPISiteProbeStoreUnavailable pins the fail-closed gate: a server built
// without the agent database must not answer "unreachable" for every site.
func TestAPISiteProbeStoreUnavailable(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodPost, siteProbePath("alpha"), apiTestToken, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (%s)", rec.Code, rec.Body)
	}
	if code := probeErrorCode(t, rec); code != "sites_unavailable" {
		t.Fatalf("code = %q, want sites_unavailable", code)
	}
}

// TestAPISiteProbeMethodNotAllowed pins that the route is a POST: a GET probe
// is a 405 naming POST, never a cached resource read or a 404.
func TestAPISiteProbeMethodNotAllowed(t *testing.T) {
	fx := newSiteFixture(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := apiDo(t, fx.s, method, siteProbePath("alpha"), apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Fatalf("Allow = %q, want POST", got)
			}
			if code := probeErrorCode(t, rec); code != "method_not_allowed" {
				t.Fatalf("code = %q", code)
			}
		})
	}
}
