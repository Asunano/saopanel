package agentcore

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// inventoryTestRoot builds a root with two real site configs, the shared
// 00-common.conf, one non-.conf file and two app directories, then pins it as
// the process layout. The cleanup restores the default before the temp tree is
// removed.
func inventoryTestRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	confDir := filepath.Join(root, "state", "site-conf")
	if err := os.MkdirAll(confDir, 0o750); err != nil {
		t.Fatal(err)
	}
	// The body is never parsed; putting the bearer token in it proves the
	// response cannot echo configuration content.
	confBody := []byte("# " + apiTestToken + "\nserver {}\n")
	for _, name := range []string{"blog.conf", "shop.conf", "00-common.conf", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(confDir, name), confBody, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	appsDir := filepath.Join(root, "apps")
	if err := os.MkdirAll(appsDir, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"nginx", "redis"} {
		if err := os.MkdirAll(filepath.Join(appsDir, id), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(appsDir, "README"), []byte("not an app\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })
	return root
}

// newInventoryAPIServer builds an unbound server whose collector reads an empty
// proc root, so host metrics are deterministic zeros.
func newInventoryAPIServer(t *testing.T) (*APIServer, *apiTestClock) {
	t.Helper()
	clock := &apiTestClock{at: apiTestNow}
	agent := &Agent{
		opts: Options{Version: "0.2.0"},
		id:   "n_inv",
		name: "test-host",
		col:  NewCollector(filepath.Join(t.TempDir(), "proc")),
		log:  discardLogger(),
	}
	s, err := NewAPIServer(agent, APIOptions{
		TokenFile: writeTokenFile(t, apiTestToken, 0o600),
		Logger:    discardLogger(),
		Now:       clock.Now,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	return s, clock
}

func inventoryRequest(t *testing.T, s *APIServer, method, rawQuery string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, apiPathInventory+rawQuery, nil)
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func inventoryWarning(inv agentapi.Inventory, code string) bool {
	for _, w := range inv.Warnings {
		if w.Code == code {
			return true
		}
	}
	return false
}

func siteIDs(inv agentapi.Inventory) []string {
	ids := make([]string, 0, len(inv.Sites))
	for _, s := range inv.Sites {
		ids = append(ids, s.ID)
	}
	return ids
}

func appIDs(inv agentapi.Inventory) []string {
	ids := make([]string, 0, len(inv.Apps))
	for _, a := range inv.Apps {
		ids = append(ids, a.ID)
	}
	return ids
}

func TestAPIInventoryDefault(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	rec := inventoryRequest(t, s, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q", ct)
	}
	etag := rec.Header().Get("ETag")
	if !strings.HasPrefix(etag, `"inv:n_inv:`) || !strings.HasSuffix(etag, `"`) {
		t.Fatalf("ETag = %q, want the §8.2 inv:<node>:<revision> form", etag)
	}

	env := envelopeOf(t, rec)
	if !env.OK || env.Error != nil {
		t.Fatalf("envelope = %+v", env)
	}
	inv := dataAs[agentapi.Inventory](t, env)
	if inv.NodeID != "n_inv" || inv.AgentVersion != "0.2.0" {
		t.Fatalf("inventory identity = %+v", inv)
	}
	if inv.ProtocolVersion != protocol.Version {
		t.Fatalf("protocol_version = %d, want %d", inv.ProtocolVersion, protocol.Version)
	}
	if !inv.GeneratedAt.Equal(apiTestNow) {
		t.Fatalf("generated_at = %v, want %v", inv.GeneratedAt, apiTestNow)
	}
	if inv.ETag != etag {
		t.Fatalf("etag in body = %q, header = %q", inv.ETag, etag)
	}
	if inv.Host.OS != runtime.GOOS || inv.Host.Arch != runtime.GOARCH {
		t.Fatalf("host os/arch = %q/%q", inv.Host.OS, inv.Host.Arch)
	}
}

func TestAPIInventoryDefaultWarnings(t *testing.T) {
	inventoryTestRoot(t)
	s, _ := newInventoryAPIServer(t)

	rec := inventoryRequest(t, s, http.MethodGet, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (%s)", rec.Code, rec.Body)
	}
	inv := dataAs[agentapi.Inventory](t, envelopeOf(t, rec))

	// Counts are always present; only the filesystem-derived sections have
	// data, and the two unmigrated sources are 0 with a warning.
	wantCounts := agentapi.Counts{Sites: 2, Apps: 2}
	if inv.Counts != wantCounts {
		t.Fatalf("counts = %+v, want %+v", inv.Counts, wantCounts)
	}
	if inv.Sites != nil || inv.Apps != nil {
		t.Fatalf("default response must not carry arrays: sites=%v apps=%v", inv.Sites, inv.Apps)
	}
	if inv.Services != nil || inv.Containers != nil {
		t.Fatalf("default response must not carry services/containers")
	}
	for _, code := range []string{agentapi.WarningDatabaseNotMigrated, agentapi.WarningCronNotMigrated} {
		if !inventoryWarning(inv, code) {
			t.Fatalf("warnings %v are missing %q", inv.Warnings, code)
		}
	}
	for _, code := range []string{agentapi.WarningServicesNotImplemented, agentapi.WarningContainersNotImplemented} {
		if inventoryWarning(inv, code) {
			t.Fatalf("warnings must not include %q when the section was not requested", code)
		}
	}
	for _, w := range inv.Warnings {
		if w.Code == "" || w.Message == "" {
			t.Fatalf("warning without code/message: %+v", w)
		}
	}
}
