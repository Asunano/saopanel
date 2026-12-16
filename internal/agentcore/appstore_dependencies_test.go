package agentcore

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/appstorerepo"
)

func dependencyManifest(id string, capabilities, requires []string) string {
	quoted := func(list []string) string {
		parts := make([]string, 0, len(list))
		for _, item := range list {
			parts = append(parts, `"`+item+`"`)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	return fmt.Sprintf(`id: %s
name: %s
version: 1.0.0
build: sao-r1
runtime:
  kind: systemd
  executable: sbin/app
install:
  type: tarball
  url: https://example.test/%s-1.0.0-sao-r1-linux-amd64.tar.gz
  sha256: "%s"
  size: 1
capabilities: %s
requires: %s
services:
  - unit: saopanel-%s
    ports: []
uninstall:
  remove: ["{prefix}"]
`, id, id, id, strings.Repeat("a", 64), quoted(capabilities), quoted(requires), id)
}

func TestAPIAppInstallRequiresCapabilities(t *testing.T) {
	fx := newAppsFixture(t)
	dir := writeCatalogManifests(t, map[string]string{
		"nginx.yaml": dependencyManifest("nginx", []string{"web-server"}, nil),
		"pma.yaml":   dependencyManifest("pma", []string{"pma"}, []string{"web-server"}),
	})
	fx.s.agent.appPaths = appPaths{ManifestDir: dir}

	rec := fx.do(t, http.MethodPost, apiPathApps+"/pma/"+appActionInstall, nil)
	apiErr := wantAPIError(t, rec, http.StatusConflict, "app_requires_missing")
	var missing []string
	if list, ok := apiErr.Details["missing"].([]any); ok {
		for _, item := range list {
			if value, ok := item.(string); ok {
				missing = append(missing, value)
			}
		}
	}
	if strings.Join(missing, ",") != "web-server" {
		t.Fatalf("missing = %v, want web-server", missing)
	}
	if total := countJobs(t, fx); total != 0 {
		t.Fatalf("job rows = %d, want 0 for an unmet requirement", total)
	}

	fx.add(t, appstorerepo.Record{ID: "nginx", Version: "1.0.0", Build: "sao-r1",
		State: appstorerepo.Running, Capabilities: []string{"web-server"}})
	rec = fx.do(t, http.MethodPost, apiPathApps+"/pma/"+appActionInstall, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("install after requirement present = %d, want 202 (%s)", rec.Code, rec.Body)
	}
}

func TestAPIAppInstallRejectsCapabilityConflict(t *testing.T) {
	fx := newAppsFixture(t)
	dir := writeCatalogManifests(t, map[string]string{
		"nginx.yaml":     dependencyManifest("nginx", []string{"web-server", "http"}, nil),
		"openresty.yaml": dependencyManifest("openresty", []string{"web-server", "lua"}, nil),
	})
	fx.s.agent.appPaths = appPaths{ManifestDir: dir}
	fx.add(t, appstorerepo.Record{ID: "nginx", Version: "1.0.0", Build: "sao-r1",
		State: appstorerepo.Running, Capabilities: []string{"web-server", "http"}})

	rec := fx.do(t, http.MethodPost, apiPathApps+"/openresty/"+appActionInstall, nil)
	apiErr := wantAPIError(t, rec, http.StatusConflict, "app_conflict")
	if apiErr.Details["conflict"] != "nginx" || apiErr.Details["capability"] != "web-server" {
		t.Fatalf("conflict details = %v", apiErr.Details)
	}
	if total := countJobs(t, fx); total != 0 {
		t.Fatalf("job rows = %d, want 0 for a conflicting provider", total)
	}
}
