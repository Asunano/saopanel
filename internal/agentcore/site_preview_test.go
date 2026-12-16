package agentcore

// P3d-4 tests for POST /v1/sites/preview. The fixture is the create fixture —
// a real SiteManager and an agent database — because preview must render exactly
// what a save would write and must leave both untouched.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const apiPathSitesPreview = apiPathSites + "/" + siteRoutePreview

// postSitePreview sends the create body to the preview route with the auth
// header every /v1 call needs.
func postSitePreview(t *testing.T, s *APIServer, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, apiPathSitesPreview, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.Header.Set("X-Request-Id", "req_site_preview_01")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// TestAPISitePreviewRendersWithoutWriting pins the contract: the answer is the
// create's rendering, and neither a site row nor a conf file exists afterwards.
func TestAPISitePreviewRendersWithoutWriting(t *testing.T) {
	fx := newSiteCreateFixture(t)
	rec := postSitePreview(t, fx.s, siteCreateBody())
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	preview := dataAs[sitePreviewResponse](t, envelopeOf(t, rec))
	for _, want := range []string{
		"server {",
		"server_name blog.example.com;",
		"root " + filepath.Join(fx.web, "blog") + ";",
		"access_log " + filepath.Join(fx.mgr.opts.LogDir, "blog.access.log") + ";",
	} {
		if !strings.Contains(preview.Conf, want) {
			t.Fatalf("conf does not contain %q:\n%s", want, preview.Conf)
		}
	}
	if n := fx.siteCount(t); n != 0 {
		t.Fatalf("site rows = %d after a preview, want 0", n)
	}
	if _, err := os.Stat(filepath.Join(fx.conf, "blog.conf")); !os.IsNotExist(err) {
		t.Fatalf("preview wrote a conf file: %v", err)
	}
}

// TestAPISitePreviewModelErrors keeps the model's stable codes on the preview
// path: a body the create would refuse is a 422 here, not a rendered file.
func TestAPISitePreviewModelErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		body map[string]any
		code string
	}{
		{"missing id", map[string]any{"domains": []string{"blog.example.com"}}, "id_required"},
		{"missing domain", map[string]any{"id": "blog"}, "domain_required"},
		{"unknown template", map[string]any{
			"id": "blog", "domains": []string{"blog.example.com"}, "template": "nope",
		}, "template_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newSiteCreateFixture(t)
			rec := postSitePreview(t, fx.s, tc.body)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422 (%s)", rec.Code, rec.Body)
			}
			env := envelopeOf(t, rec)
			if env.Error == nil || env.Error.Code != tc.code {
				t.Fatalf("envelope = %+v, want code %q", env, tc.code)
			}
			if n := fx.siteCount(t); n != 0 {
				t.Fatalf("site rows = %d after a refused preview, want 0", n)
			}
		})
	}
}

// TestAPISitePreviewOnlyPost: the route is matched before {id}, and a GET on it
// is a method error rather than a site read or a fall-through 404.
func TestAPISitePreviewOnlyPost(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			fx := newSiteCreateFixture(t)
			rec := apiDo(t, fx.s, method, apiPathSitesPreview, apiTestToken, "")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405 (%s)", rec.Code, rec.Body)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Fatalf("Allow = %q, want POST", got)
			}
			env := envelopeOf(t, rec)
			if env.Error == nil || env.Error.Code != "method_not_allowed" {
				t.Fatalf("envelope = %+v, want method_not_allowed", env)
			}
		})
	}
}

// TestAPISitePreviewUnavailable pins the gate: without a SiteManager there are
// no directories to render into, so the route is 503. The database is not part
// of the gate: a manager alone renders the same file.
func TestAPISitePreviewUnavailable(t *testing.T) {
	t.Run("no site manager", func(t *testing.T) {
		s, _ := newTestAPIServer(t, APIOptions{})
		rec := postSitePreview(t, s, siteCreateBody())
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (%s)", rec.Code, rec.Body)
		}
		if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "sites_unavailable" {
			t.Fatalf("envelope = %+v, want sites_unavailable", env)
		}
	})
	t.Run("database is not required", func(t *testing.T) {
		base := t.TempDir()
		mgr := NewSiteManager(SiteOptions{
			WebRoot:  filepath.Join(base, "www"),
			LogDir:   filepath.Join(base, "logs"),
			CertDir:  filepath.Join(base, "state", "certs"),
			AcmeRoot: filepath.Join(base, "state", "acme"),
		}, discardLogger())
		s, _ := newTestAPIServer(t, APIOptions{})
		s.agent.site = mgr
		rec := postSitePreview(t, s, siteCreateBody())
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
		}
		preview := dataAs[sitePreviewResponse](t, envelopeOf(t, rec))
		if !strings.Contains(preview.Conf, "root "+filepath.Join(mgr.opts.WebRoot, "blog")+";") {
			t.Fatalf("conf has no root under the manager web root:\n%s", preview.Conf)
		}
	})
}
