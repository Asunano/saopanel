package agentcore

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

func TestAPIInventoryMethodNotAllowed(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			rec := inventoryRequest(t, s, method, "", nil)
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

func TestAPIInventoryRequiresAuth(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	req := httptest.NewRequest(http.MethodGet, apiPathInventory, nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no token status = %d, want 401", rec.Code)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "unauthenticated" {
		t.Fatalf("envelope = %+v", env)
	}

	req = httptest.NewRequest(http.MethodGet, apiPathInventory, nil)
	req.Header.Set("Authorization", "Bearer not-the-token")
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", rec.Code)
	}
	if env := envelopeOf(t, rec); env.Error == nil || env.Error.Code != "token_invalid" {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestAPIInventoryDoesNotLeakPathsOrSecrets(t *testing.T) {
	root := inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	rec := inventoryRequest(t, s, http.MethodGet, "?include=sites,apps,services,containers", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, secret := range []string{root, apiTestToken, "api.token", "site-conf", ".conf"} {
		if strings.Contains(body, secret) {
			t.Fatalf("response leaks %q: %s", secret, body)
		}
	}
}

func TestAPIInventoryUnreadableSitesWarns(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o750); err != nil {
		t.Fatal(err)
	}
	// A file where the directory belongs: ReadDir fails with ENOTDIR, not
	// fs.ErrNotExist, and the section must degrade, not 500.
	if err := os.WriteFile(filepath.Join(root, "state", "site-conf"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })

	s, _ := newInventoryAPIServer(t)
	rec := inventoryRequest(t, s, http.MethodGet, "?include=sites", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	inv := dataAs[agentapi.Inventory](t, envelopeOf(t, rec))
	if !inventoryWarning(inv, agentapi.WarningSitesUnavailable) {
		t.Fatalf("warnings = %+v, want sites_unavailable", inv.Warnings)
	}
	if inv.Counts.Sites != 0 || inv.Sites != nil {
		t.Fatalf("unreadable sites must stay 0/absent: counts=%+v sites=%v", inv.Counts, inv.Sites)
	}
}

func TestAPIInventoryWithoutCollectorWarns(t *testing.T) {
	// A partially constructed agent (the shape the existing API tests build)
	// must answer with a warning instead of panicking on a nil collector.
	inventoryTestRoot(t)
	clock := &apiTestClock{at: apiTestNow}
	agent := &Agent{opts: Options{Version: "0.2.0"}, id: "n_bare", log: discardLogger()}
	s, err := NewAPIServer(agent, APIOptions{
		TokenFile: writeTokenFile(t, apiTestToken, 0o600),
		Logger:    discardLogger(),
		Now:       clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := inventoryRequest(t, s, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	inv := dataAs[agentapi.Inventory](t, envelopeOf(t, rec))
	if !inventoryWarning(inv, agentapi.WarningHostUnavailable) {
		t.Fatalf("warnings = %+v, want host_unavailable", inv.Warnings)
	}
	if inv.Host.Hostname != "" || inv.Host.UptimeSec != 0 {
		t.Fatalf("host = %+v, want zeros", inv.Host)
	}
}
