package agentcore

// P4b-4 tests for POST /v1/apps/index/refresh: the one synchronous write of the
// signed app-index surface.
//
// The route is tested against the real index.Manager, not a fake: Status and
// Refresh are methods on that concrete type, and the contract a panel depends on
// is "the source was fetched once and the returned status is the generation the
// node now serves", which only the real cache can answer. A fake HTTP source is
// therefore what gets injected: a locally signed index document, its Ed25519
// signature and one manifest, so a success means verification passed.
//
// These live in their own file because api_apps_index_test.go is at the
// architecture budget (lintarch rule 8): the read route and the refresh route
// are two contracts, and the refresh's fixtures are the larger half.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/appstorerepo"
	"saopanel/pkg/agentapi"
)

// testIndexManifest is one manifest the index package's own validator accepts
// (its fixture uses the same shape). A refresh that reaches the manifest stage
// must fail on the checksum or signature, never on a malformed file.
func testIndexManifest(id, version string) []byte {
	return []byte(`id: ` + id + `
name: ` + id + `
version: ` + version + `
build: sao-r1
runtime:
  kind: systemd
  executable: sbin/app
install:
  type: tarball
  url: https://example.invalid/` + id + `-` + version + `-sao-r1-linux-amd64.tar.gz
  sha256: "a11c5eeee2e257f4478f0e649f84b0040787d277d2d3e5233952aa6b6dcb80ad"
  size: 1
capabilities: [web-server]
services:
  - unit: saopanel-` + id + `
    ports: [8080]
uninstall:
  remove: ["{prefix}"]
`)
}

// indexSourceServer is a signed source the manager can verify: one index
// document with one app, the signature over its exact bytes, and the manifest
// whose sha256 the document commits to.
type indexSourceServer struct {
	server       *httptest.Server
	publicKey    string
	index        []byte
	signature    []byte
	manifest     []byte
	indexHits    atomic.Int64
	manifestHits atomic.Int64
	// failIndex makes /index.json answer 502 so the download failure path is
	// reachable without any network stub of the manager itself.
	failIndex bool
}

const testIndexManifestFile = "alpha.yaml"

func newIndexSourceServer(t *testing.T) *indexSourceServer {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	body := testIndexManifest("alpha", "1.27.0")
	sum := sha256.Sum256(body)
	idx := index.Index{
		Version:     index.Version,
		GeneratedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		Apps: []index.App{{
			ID: "alpha", Manifest: testIndexManifestFile,
			SHA256: hex.EncodeToString(sum[:]),
		}},
	}
	raw, err := json.Marshal(idx)
	if err != nil {
		t.Fatalf("marshal index: %v", err)
	}
	src := &indexSourceServer{
		publicKey: base64.StdEncoding.EncodeToString(pub),
		index:     raw,
		signature: []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))),
		manifest:  body,
	}
	src.server = httptest.NewServer(http.HandlerFunc(src.serve))
	t.Cleanup(src.server.Close)
	return src
}

func (s *indexSourceServer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/index.json":
		s.indexHits.Add(1)
		if s.failIndex {
			http.Error(w, "source is down", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(s.index)
	case "/index.json.sig":
		_, _ = w.Write(s.signature)
	case "/" + testIndexManifestFile:
		s.manifestHits.Add(1)
		_, _ = w.Write(s.manifest)
	default:
		http.NotFound(w, r)
	}
}

// config is the manager wiring the agent itself would build from the two
// environment variables: same source pair, a fresh cache directory per test.
func (s *indexSourceServer) config(t *testing.T) index.Config {
	t.Helper()
	return index.Config{
		URL:       s.server.URL + "/index.json",
		PublicKey: s.publicKey,
		CacheDir:  t.TempDir(),
	}
}

// signedSourceStatus is the whole DTO a successful refresh answers with: the
// cache is active, one manifest was verified, and the source is the configured
// URL. The two timestamps come from the document and the verification clock,
// so the caller checks for presence rather than a literal.
func signedSourceStatus(source string) agentapi.AppIndexStatus {
	return agentapi.AppIndexStatus{
		Configured: true, Mode: "signed", Source: source,
		Cached: true, ManifestCount: 1,
	}
}

// refreshServer builds a bare server (no ledger, no database) and injects the
// manager. The index surface needs neither: the status route already answers on
// such a node, and the refresh only touches the manager's cache.
func refreshServer(t *testing.T, m *index.Manager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.appIndex = m
	return s
}

// No manager (no agent data root) and a manager without a usable source pair
// are the same answer: 503 appstore_index_unconfigured, the code the GET status
// already explains. The refresh must fail closed before any approval is spent,
// and must never look like "there is nothing to refresh" (an empty 200) or like
// a missing endpoint (404).
func TestAPIAppIndexRefreshUnconfigured(t *testing.T) {
	cases := []struct {
		name  string
		build func(t *testing.T) *APIServer
	}{
		{"no manager", func(t *testing.T) *APIServer {
			s, _ := newTestAPIServer(t, APIOptions{})
			return s
		}},
		{"empty source", func(t *testing.T) *APIServer {
			clearIndexEnv(t)
			return newRootedIndexServer(t, t.TempDir())
		}},
		{"half configured", func(t *testing.T) *APIServer {
			// A URL without the key is a configuration error: Configured() is
			// false, so the refresh refuses exactly like a missing source.
			t.Setenv(index.EnvURL, testIndexURL)
			t.Setenv(index.EnvPublicKey, "")
			return newRootedIndexServer(t, t.TempDir())
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.build(t)
			rec := apiDo(t, s, http.MethodPost, apiPathAppsIndexRefresh, apiTestToken,
				"req_app_index_refresh_unconfigured")
			wantAPIError(t, rec, http.StatusServiceUnavailable, index.CodeUnconfigured)
			if apiCodeAppIndexUnconfigured != index.CodeUnconfigured {
				t.Fatalf("route code %q drifted from the index package's %q",
					apiCodeAppIndexUnconfigured, index.CodeUnconfigured)
			}
		})
	}
}

// The successful refresh is synchronous: one 200 carrying exactly the refreshed
// AppIndexStatus (no app rows, no job id), one fetch of the index and of the
// manifest, and a cache the following read serves without another download.
func TestAPIAppIndexRefreshOK(t *testing.T) {
	src := newIndexSourceServer(t)
	s := refreshServer(t, index.New(src.config(t), discardLogger()))

	rec := apiDo(t, s, http.MethodPost, apiPathAppsIndexRefresh, apiTestToken,
		"req_app_index_refresh_ok")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec))
	want := signedSourceStatus(src.server.URL + "/index.json")
	if got.Configured != want.Configured || got.Mode != want.Mode ||
		got.Source != want.Source || got.Cached != want.Cached ||
		got.ManifestCount != want.ManifestCount {
		t.Fatalf("status = %+v, want %+v", got, want)
	}
	if got.GeneratedAt == "" || got.LastRefreshAt == "" || got.LastError != "" {
		t.Fatalf("status = %+v, want both timestamps and no error", got)
	}
	// The payload is the status alone: an "apps" array here would make the
	// panel believe the refresh also returned the ledger.
	if strings.Contains(rec.Body.String(), `"apps"`) {
		t.Fatalf("refresh answered app rows: %s", rec.Body)
	}
	if n := src.indexHits.Load(); n != 1 {
		t.Fatalf("index download count = %d, want 1", n)
	}
	if n := src.manifestHits.Load(); n != 1 {
		t.Fatalf("manifest download count = %d, want 1", n)
	}

	// The generation is active for the read, which must not download again.
	read := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken,
		"req_app_index_after_refresh")
	if read.Code != http.StatusOK {
		t.Fatalf("status read = %d: %s", read.Code, read.Body)
	}
	if after := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, read)); after.Mode != "signed" ||
		after.ManifestCount != 1 {
		t.Fatalf("read after refresh = %+v, want the signed generation", after)
	}
	if n := src.indexHits.Load(); n != 1 {
		t.Fatalf("the status read downloaded the index: %d fetches", n)
	}
}

// The synchronous refresh can outlast the server's 30s WriteTimeout, so the
// route must raise the write deadline to its own budget plus the margin.
func TestAPIAppIndexRefreshExtendsWriteDeadline(t *testing.T) {
	src := newIndexSourceServer(t)
	s := refreshServer(t, index.New(src.config(t), discardLogger()))
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	req := httptest.NewRequest(http.MethodPost, apiPathAppsIndexRefresh, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !rec.set {
		t.Fatal("refresh kept the server's 30s write timeout")
	}
	if got := time.Until(rec.until); got < appIndexRefreshTimeout {
		t.Fatalf("write deadline in %s, want at least %s", got, appIndexRefreshTimeout)
	}
}

// A source that cannot be fetched is an error answer, not a 200 that pretends
// the catalogue changed: the manager keeps the previous generation, the code is
// the manager's own (appstore_index_download_failed), and the HTTP class is 502
// because the node itself did nothing wrong. The same reason is still readable
// from the status route.
func TestAPIAppIndexRefreshSourceFailure(t *testing.T) {
	src := newIndexSourceServer(t)
	src.failIndex = true
	s := refreshServer(t, index.New(src.config(t), discardLogger()))

	rec := apiDo(t, s, http.MethodPost, apiPathAppsIndexRefresh, apiTestToken,
		"req_app_index_refresh_down")
	wantAPIError(t, rec, http.StatusBadGateway, index.CodeDownloadFailed)

	read := apiDo(t, s, http.MethodGet, apiPathAppsIndex, apiTestToken,
		"req_app_index_after_failure")
	if read.Code != http.StatusOK {
		t.Fatalf("status read = %d: %s", read.Code, read.Body)
	}
	after := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, read))
	if after.Mode != "local" || after.LastErrorCode != index.CodeDownloadFailed {
		t.Fatalf("read after a failed refresh = %+v, want local with the code", after)
	}
}

// A source that answers but cannot be verified is 422: the node reached it, so
// 502 would blame the network, and the code names the real problem. The
// signature is over different bytes than the document.
func TestAPIAppIndexRefreshSignatureInvalid(t *testing.T) {
	src := newIndexSourceServer(t)
	src.signature = []byte(base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize)))
	s := refreshServer(t, index.New(src.config(t), discardLogger()))

	rec := apiDo(t, s, http.MethodPost, apiPathAppsIndexRefresh, apiTestToken,
		"req_app_index_refresh_sig")
	wantAPIError(t, rec, http.StatusUnprocessableEntity, index.CodeSignatureInvalid)
}

// The index surface has exactly one write: every other method on the refresh
// path is 405 with POST as the allowed method, and never the status read.
func TestAPIAppIndexRefreshMethodNotAllowed(t *testing.T) {
	src := newIndexSourceServer(t)
	s := refreshServer(t, index.New(src.config(t), discardLogger()))

	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut,
		http.MethodDelete, http.MethodPatch} {
		rec := apiDo(t, s, method, apiPathAppsIndexRefresh, apiTestToken, "req_app_index_refresh_405")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodPost {
			t.Fatalf("%s Allow = %q, want POST", method, got)
		}
	}
	if n := src.indexHits.Load(); n != 0 {
		t.Fatalf("a rejected method refreshed %d time(s)", n)
	}
}

// Every /v1 route sits behind the token, the refresh included: an anonymous
// POST must not download an index.
func TestAPIAppIndexRefreshAuthRequired(t *testing.T) {
	src := newIndexSourceServer(t)
	s := refreshServer(t, index.New(src.config(t), discardLogger()))

	rec := apiDo(t, s, http.MethodPost, apiPathAppsIndexRefresh, "", "req_app_index_refresh_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
	if n := src.indexHits.Load(); n != 0 {
		t.Fatalf("an unauthenticated request refreshed %d time(s)", n)
	}
}

// "index" stays reserved for the refresh too: a ledger row with that id does
// not turn POST /v1/apps/index/refresh into an action on an app, and the
// status path still answers the status.
func TestAPIAppIndexRefreshReservedBeforeAppID(t *testing.T) {
	src := newIndexSourceServer(t)
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "index", Version: "9.9.9", Build: "b0",
		VersionDir: "/opt/saopanel/apps/index/9.9.9",
		State:      appstorerepo.Running,
	})
	fx.s.appIndex = index.New(src.config(t), discardLogger())

	rec := fx.do(t, http.MethodPost, apiPathAppsIndexRefresh, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if got := dataAs[agentapi.AppIndexStatus](t, envelopeOf(t, rec)); got.Mode != "signed" {
		t.Fatalf("refresh = %+v, want the signed status", got)
	}
	if rec := fx.do(t, http.MethodPost, apiPathAppsIndex+"/refresh/extra", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 for a deeper path (%s)", rec.Code, rec.Body)
	}
}

// The refresh is the tool the panel mints and the agent checks: one POST tool
// at risk=write, and the timeout bound the synchronous answer depends on.
func TestAPIAppIndexRefreshToolWiring(t *testing.T) {
	if got := writeToolMethod[apiToolAppstoreIndex]; got != http.MethodPost {
		t.Fatalf("writeToolMethod[%q] = %q, want POST", apiToolAppstoreIndex, got)
	}
	if got := toolRisk(apiToolAppstoreIndex); got != apiApprovalRiskWrite {
		t.Fatalf("toolRisk(%q) = %q, want write", apiToolAppstoreIndex, got)
	}
	if apiToolAppstoreIndex != "appstore.index" {
		t.Fatalf("tool id = %q, want the §9.3 wire id", apiToolAppstoreIndex)
	}
	if appIndexRefreshTimeout <= 0 || appIndexRefreshTimeout > 5*time.Minute {
		t.Fatalf("refresh timeout = %s, want a bounded positive budget", appIndexRefreshTimeout)
	}
}
