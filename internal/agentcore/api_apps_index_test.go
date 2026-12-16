package agentcore

// P4b-3 tests for GET /v1/apps/index: the read-only app-index status.
//
// The route reports the index.Manager's snapshot and never refreshes, so the
// tests pin three things a poller depends on: a server without a manager still
// answers with an explained status instead of 503 (or an app id lookup), the
// DTO carries the manager's fields rather than a hardcoded mode, and the route
// is reserved: /v1/apps/index is not the installation whose id is "index".

import (
	"crypto/ed25519"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/appstorerepo"
	"saopanel/pkg/agentapi"
)

const testIndexURL = "https://apps.example.test/index.json"

// testIndexPublicKey is a syntactically valid 32-byte Ed25519 key: no refresh
// runs in these tests, so its value only has to pass the manager's config check.
func testIndexPublicKey() string {
	return base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
}

// newTestIndexManager builds a real manager, not a fake: Status() is a method on
// the concrete type, and the handler must read through that type.
func newTestIndexManager(t *testing.T, cfg index.Config) (*index.Manager, string) {
	t.Helper()
	cfg.CacheDir = t.TempDir()
	return index.New(cfg, discardLogger()), cfg.CacheDir
}

// newRootedIndexServer builds a server whose agent carries a data root: that is
// what the default index manager derives its cache directory from. The shared
// fixture leaves Root empty on purpose (it is about routing), so the default
// manager there is nil.
func newRootedIndexServer(t *testing.T, root string) *APIServer {
	t.Helper()
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		Now:             clock.Now,
		Logger:          discardLogger(),
		DisableApproval: true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s
}

// clearIndexEnv isolates a test from an ambient SAOPANEL_APPSTORE_* pair: the
// source is process configuration, so a machine that has one would otherwise
// change what these tests build.
func clearIndexEnv(t *testing.T) {
	t.Helper()
	t.Setenv(index.EnvURL, "")
	t.Setenv(index.EnvPublicKey, "")
}

// A server without an agent data root has no cache directory, so it keeps a nil
// manager and answers the unconfigured status. It must not answer 503
// apps_unavailable: this fixture has no node database either, and the index
// status is where a broken source is explained.
func TestAPIAppIndexUnconfiguredWithoutManager(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	if s.appIndex != nil {
		t.Fatal("appIndex must stay nil without a data root")
	}
	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_nil")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if want := (agentapi.AppIndexStatus{Mode: "unconfigured"}); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
}

// The default manager is wired from the data root, not injected: a server built
// for a node always has one, its cache sits under <root>/state/appstore/index,
// and construction alone neither loads the cache nor reaches the network.
func TestAPIAppIndexDefaultManagerFromDataRoot(t *testing.T) {
	clearIndexEnv(t)
	root := t.TempDir()
	s := newRootedIndexServer(t, root)

	if s.appIndex == nil {
		t.Fatal("the default manager must be wired when the agent has a data root")
	}
	cacheDir := filepath.Join(root, "state", "appstore", "index")
	if got := s.appIndex.CacheDir(); got != cacheDir {
		t.Fatalf("cache dir = %q, want %q", got, cacheDir)
	}
	if s.appIndex.Configured() {
		t.Fatal("an empty environment must leave the source unconfigured")
	}

	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_default")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if want := (agentapi.AppIndexStatus{Mode: "local", Source: "local"}); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	// Nothing was loaded and nothing was created: the status is a read of a
	// manager that has never touched the cache.
	if entries, err := os.ReadDir(cacheDir); err == nil {
		t.Fatalf("the default manager created %s with %d entries", cacheDir, len(entries))
	} else if !os.IsNotExist(err) {
		t.Fatalf("read cache dir: %v", err)
	}
}

// The environment is the only source switch: a pair turns configured on, and
// neither building the server nor reading the status makes a request. An agent
// start must not download an index, and a poll must not either.
func TestAPIAppIndexDefaultManagerConfiguredFromEnv(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "no request is expected", http.StatusTeapot)
	}))
	defer srv.Close()
	source := srv.URL + "/index.json"
	t.Setenv(index.EnvURL, source)
	t.Setenv(index.EnvPublicKey, testIndexPublicKey())

	root := t.TempDir()
	s := newRootedIndexServer(t, root)
	if s.appIndex == nil {
		t.Fatal("the default manager must be wired when the agent has a data root")
	}
	if !s.appIndex.Configured() {
		t.Fatal("a URL/key pair must configure the default manager")
	}

	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_env")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if want := (agentapi.AppIndexStatus{Configured: true, Mode: "local", Source: source}); got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the server made %d index requests, want 0", n)
	}
	cacheDir := filepath.Join(root, "state", "appstore", "index")
	if entries, err := os.ReadDir(cacheDir); err == nil {
		t.Fatalf("a configured manager wrote the cache: %v", entries)
	} else if !os.IsNotExist(err) {
		t.Fatalf("read cache dir: %v", err)
	}
}

// A half-configured environment reaches the manager as a configuration error,
// not as "local": the default wiring carries the pair through unchanged so the
// panel can explain appstore_index_config_invalid.
func TestAPIAppIndexDefaultManagerHalfConfigured(t *testing.T) {
	t.Setenv(index.EnvURL, testIndexURL)
	t.Setenv(index.EnvPublicKey, "")
	s := newRootedIndexServer(t, t.TempDir())
	if s.appIndex == nil {
		t.Fatal("the default manager must be wired when the agent has a data root")
	}
	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_halfcfg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if got.Configured || got.Mode != "unconfigured" || got.Source != testIndexURL {
		t.Fatalf("status = %+v, want unconfigured at %s", got, testIndexURL)
	}
	if got.LastErrorCode != index.CodeConfigInvalid || got.LastError == "" {
		t.Fatalf("error = %q/%q, want %s and prose", got.LastErrorCode, got.LastError,
			index.CodeConfigInvalid)
	}
}

// The handler maps the manager's snapshot, so a configured source reports
// configured/local with its URL and no invented error. The cache directory
// stays empty: a GET is not a refresh.
func TestAPIAppIndexInjectedManager(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	m, cacheDir := newTestIndexManager(t, index.Config{
		URL: testIndexURL, PublicKey: testIndexPublicKey(),
	})
	s.appIndex = m

	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_wired")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	want := agentapi.AppIndexStatus{Configured: true, Mode: "local", Source: testIndexURL}
	if got != want {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	// last_error_code is omitted when there is no error, not sent as "".
	if strings.Contains(rec.Body.String(), `"last_error_code"`) {
		t.Fatalf("empty last_error_code was serialised: %s", rec.Body)
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatalf("read cache dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("a GET wrote the cache: %v", entries)
	}
}

// A half-configured source does not fail construction: the manager explains it
// in its status, and the route must carry that prose and code so the panel can
// show why the index is not signed. The source URL is still reported.
func TestAPIAppIndexManagerConfigError(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	s.appIndex, _ = newTestIndexManager(t, index.Config{URL: testIndexURL})

	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken, "req_app_index_badcfg")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if got.Configured || got.Mode != "unconfigured" || got.Source != testIndexURL {
		t.Fatalf("status = %+v, want unconfigured at %s", got, testIndexURL)
	}
	if got.LastErrorCode != index.CodeConfigInvalid || got.LastError == "" {
		t.Fatalf("error = %q/%q, want %s and prose", got.LastErrorCode, got.LastError,
			index.CodeConfigInvalid)
	}
}

// The route exists but only for reads: a write method is 405, not 404 and not a
// lifecycle action on an app whose id is "index".
func TestAPIAppIndexMethodNotAllowed(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := apiDo(t, s, method, apiPathAppsIndex, apiTestToken, "req_app_index_405")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodGet {
			t.Fatalf("%s Allow = %q, want GET", method, got)
		}
	}
}

// Every /v1 route sits behind the token; the index status is no exception.
func TestAPIAppIndexAuthRequired(t *testing.T) {
	s, _ := newTestAPIServer(t, APIOptions{})
	rec := apiDo(t, s, http.MethodGet, apiPathAppsIndex, "", "req_app_index_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}

// "index" is a reserved segment: even with a ledger row of that id, the route
// answers the index status, while the row stays visible in the list and other
// app ids keep resolving. This is the priority the old {id} split lacked.
func TestAPIAppIndexReservedBeforeAppID(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "index", Version: "9.9.9", Build: "b0",
		VersionDir: "/opt/saopanel/apps/index/9.9.9",
		State:      appstorerepo.Running,
	})
	fx.add(t, appstorerepo.Record{
		ID: "nginx", Version: "1.27.0", Build: "b1",
		VersionDir: "/opt/saopanel/apps/nginx/1.27.0",
		State:      appstorerepo.Stopped,
	})
	fx.s.appIndex, _ = newTestIndexManager(t, index.Config{
		URL: testIndexURL, PublicKey: testIndexPublicKey(),
	})

	rec := fx.do(t, http.MethodGet, apiPathAppsIndex, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	// Decoding into AppIndexStatus proves the body is the status: an App would
	// leave mode empty and configured false.
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	if !got.Configured || got.Mode != "local" || got.Source != testIndexURL {
		t.Fatalf("status = %+v, want the index status, not an app", got)
	}

	list := dataAs[agentapi.AppList](t, envelopeOf(t, fx.do(t, http.MethodGet, apiPathApps, nil)))
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	if len(ids) != 2 || ids[0] != "index" || ids[1] != "nginx" {
		t.Fatalf("installed ids = %v, want index and nginx", ids)
	}
	app := dataAs[agentapi.App](t, envelopeOf(t, fx.do(t, http.MethodGet, apiPathApps+"/nginx", nil)))
	if app.ID != "nginx" {
		t.Fatalf("GET /v1/apps/nginx = %+v", app)
	}
}
