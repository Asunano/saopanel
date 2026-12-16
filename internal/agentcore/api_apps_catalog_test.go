package agentcore

// P4b-5 tests for GET /v1/apps/catalog: the installable-app catalogue.
//
// These pin the behaviour the panel store depends on. A missing or empty
// manifest directory is an empty array (a node may ship no packages); a broken
// manifest is skipped and logged instead of hiding the rest of the store; the
// route does not need the installed ledger; and "catalog" is reserved before
// /v1/apps/{id}. The manifests are real files read by internal/appstore/manifest,
// not fake structs, because the catalogue's whole job is to project that loader.

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"saopanel/internal/core/appstorerepo"
	"saopanel/pkg/agentapi"
)

// catalogSystemdManifest is a complete service app. The checksum is uppercase
// on purpose: the DTO lowercases it, and the manifest loader accepts either
// case, so a handler that echoes it verbatim would fail the expectation.
const catalogSystemdManifest = `id: alpha
name: Alpha
version: 1.2.3
build: sao-r1
summary: Alpha service app
runtime:
  kind: systemd
  executable: bin/alpha
install:
  type: tarball
  url: https://dl.example.test/alpha-1.2.3-sao-r1-linux-amd64.tar.gz
  sha256: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
  size: 42
ports: [8080]
requires: [web-server]
capabilities: [service]
services:
  - unit: saopanel-alpha
    ports: [8080]
uninstall:
  remove: ["{prefix}"]
`

// catalogFilesManifest is the other install shape: files on disk for a server
// that already runs, so it has no unit and reports runtime files.
const catalogFilesManifest = `id: pma
name: phpMyAdmin
version: 5.2.1
build: sao-r2
kind: files
summary: Database web UI
install:
  type: tarball
  url: https://dl.example.test/pma-5.2.1-sao-r2-linux-amd64.tar.gz
  sha256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  size: 7
ports: [80]
requires: [php83_fpm]
uninstall:
  remove: ["{prefix}"]
`

// catalogDockerManifest is the container shape: no tarball, no sha256, and the
// runtime word the panel uses to show a container card.
const catalogDockerManifest = `id: redis
name: Redis
version: 7.4.0
build: sao-r3
summary: Key-value store
runtime: docker
docker:
  image: redis:7.4
  ports:
    - "6379:6379"
uninstall:
  remove: ["{prefix}"]
`

// catalogServer builds a server whose agent points at dir. It needs no node
// database: the catalogue is a directory read, and that independence is one of
// the things the tests assert.
func catalogServer(t *testing.T, dir string, log *slog.Logger) *APIServer {
	t.Helper()
	opts := APIOptions{}
	if log != nil {
		opts.Logger = log
	}
	s, _ := newTestAPIServer(t, opts)
	s.agent.appPaths = appPaths{ManifestDir: dir}
	return s
}

// writeCatalogManifests writes each body under dir/name and returns dir.
func writeCatalogManifests(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	return dir
}

// TestAPIAppCatalogEmptyAndMissing: both states are a servable empty store, not
// an error and not a null array.
func TestAPIAppCatalogEmptyAndMissing(t *testing.T) {
	for name, dir := range map[string]string{
		"empty":   t.TempDir(),
		"missing": filepath.Join(t.TempDir(), "absent"),
	} {
		t.Run(name, func(t *testing.T) {
			s := catalogServer(t, dir, nil)
			rec := apiDo(t, s, http.MethodGet, apiPathAppsCatalog, apiTestToken, "req_app_catalog_empty")
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), `"items":[]`) {
				t.Fatalf("empty catalogue encoded as null or another shape: %s", rec.Body)
			}
			got := dataAs[agentapi.AppCatalogList](t, envelopeOf(t, rec))
			if got.Items == nil || len(got.Items) != 0 {
				t.Fatalf("items = %v, want an empty array", got.Items)
			}
		})
	}
}

// TestAPIAppCatalogLoadsAndSkipsBroken checks the whole projection plus the
// skip rule: one malformed release must not turn the store into a 500 or hide
// its siblings, and the skip must be visible in the agent log.
func TestAPIAppCatalogLoadsAndSkipsBroken(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	dir := writeCatalogManifests(t, map[string]string{
		"alpha.yaml":  catalogSystemdManifest,
		"pma.yaml":    catalogFilesManifest,
		"redis.yaml":  catalogDockerManifest,
		"broken.yaml": "id: broken\nthis is not yaml: [\n",
	})
	s := catalogServer(t, dir, log)

	rec := apiDo(t, s, http.MethodGet, apiPathAppsCatalog, apiTestToken, "req_app_catalog_load")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 with the broken file skipped (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.AppCatalogList](t, envelopeOf(t, rec))
	ids := make([]string, 0, len(list.Items))
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	if !slices.Equal(ids, []string{"alpha", "pma", "redis"}) {
		t.Fatalf("ids = %v, want alpha,pma,redis", ids)
	}

	alpha := list.Items[0]
	want := agentapi.AppCatalogEntry{
		ID: "alpha", Name: "Alpha", Version: "1.2.3", Summary: "Alpha service app",
		Kind: "", Runtime: "systemd", Ports: []int{8080},
		Requires: []string{"web-server"}, Capabilities: []string{"service"},
		SHA256: strings.Repeat("a", 64), Manifest: "alpha.yaml",
	}
	if !reflect.DeepEqual(alpha, want) {
		t.Fatalf("alpha = %+v, want %+v", alpha, want)
	}
	if pma := list.Items[1]; pma.Kind != "files" || pma.Runtime != "files" || pma.SHA256 == "" {
		t.Fatalf("files app = %+v, want kind/runtime files and a checksum", pma)
	}
	if redis := list.Items[2]; redis.Runtime != "docker" || redis.SHA256 != "" {
		t.Fatalf("docker app = %+v, want runtime docker and no tarball checksum", redis)
	}
	// The manifest field is a base name, never the node's absolute layout.
	if strings.Contains(rec.Body.String(), dir) {
		t.Fatalf("catalogue leaked the manifest directory: %s", rec.Body)
	}
	// Installation state belongs to the ledger, not the catalogue.
	if strings.Contains(rec.Body.String(), `"state"`) {
		t.Fatalf("catalogue carries install state: %s", rec.Body)
	}
	if !strings.Contains(logs.String(), "app manifest skipped") ||
		!strings.Contains(logs.String(), "broken.yaml") {
		t.Fatalf("broken manifest was not logged: %s", logs.String())
	}

	// The first catalog read proves the route does not need the installed
	// ledger (this fixture has no node database).
	if s.apps != nil {
		t.Fatal("catalogue fixture unexpectedly has an app store")
	}
}

// TestAPIAppCatalogReservedBeforeAppID: even with a ledger row named "catalog",
// the reserved route answers the catalogue, and the row stays visible in the
// installed list (a reserved segment is not addressable as an id, the same rule
// apiPathAppsIndex already applies).
func TestAPIAppCatalogReservedBeforeAppID(t *testing.T) {
	fx := newAppsFixture(t)
	fx.add(t, appstorerepo.Record{
		ID: "catalog", Version: "9.9.9", Build: "b0",
		VersionDir: "/opt/saopanel/apps/catalog/9.9.9",
		State:      appstorerepo.Running,
	})
	fx.s.agent.appPaths = appPaths{ManifestDir: writeCatalogManifests(t, map[string]string{
		"alpha.yaml": catalogSystemdManifest,
	})}

	rec := fx.do(t, http.MethodGet, apiPathAppsCatalog, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	list := dataAs[agentapi.AppCatalogList](t, envelopeOf(t, rec))
	if len(list.Items) != 1 || list.Items[0].ID != "alpha" {
		t.Fatalf("catalogue = %+v, want alpha, not the app named catalog", list.Items)
	}

	// The row is still in the installed ledger; only GET by its id is shadowed
	// by the reserved catalogue segment.
	apps := dataAs[agentapi.AppList](t, envelopeOf(t, fx.do(t, http.MethodGet, apiPathApps, nil)))
	if len(apps.Items) != 1 || apps.Items[0].ID != "catalog" || apps.Items[0].AppVersion != "9.9.9" {
		t.Fatalf("installed list = %+v, want the row named catalog", apps.Items)
	}
}

// TestAPIAppCatalogMethodNotAllowed: the path exists only for reads.
func TestAPIAppCatalogMethodNotAllowed(t *testing.T) {
	s := catalogServer(t, t.TempDir(), nil)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := apiDo(t, s, method, apiPathAppsCatalog, apiTestToken, "req_app_catalog_405")
		wantAPIError(t, rec, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := rec.Header().Get("Allow"); got != http.MethodGet {
			t.Fatalf("%s Allow = %q, want GET", method, got)
		}
	}
}

// TestAPIAppCatalogAuthRequired: every /v1 route sits behind the token.
func TestAPIAppCatalogAuthRequired(t *testing.T) {
	s := catalogServer(t, t.TempDir(), nil)
	rec := apiDo(t, s, http.MethodGet, apiPathAppsCatalog, "", "req_app_catalog_auth")
	wantAPIError(t, rec, http.StatusUnauthorized, "unauthenticated")
}
