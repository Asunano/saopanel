package site

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/paths"
)

// legacyBackfillSites is the row set of a panel that predates the version
// table. The roots are the model's own, built from internal/paths: a fixture
// that names a tree by hand goes stale the moment the layout moves.
var legacyBackfillSites = fmt.Sprintf(`INSERT INTO sp_sites
	(id, name, domains, root, runtime, listen_port, created_at, updated_at)
	VALUES
	('static', 'Static', '["static.test"]', '%s', 'static', 80, 1100, 2100),
	('proxy-tcp', 'Proxy TCP', '["tcp.test"]', '%s', 'proxy', 80, 1101, 2101),
	('proxy-unix', 'Proxy Unix', '["unix.test"]', '%s', 'proxy', 80, 1102, 2102),
	('missing', 'Missing', '["missing.test"]', '%s', 'static', 80, 1103, 2103)`,
	paths.SiteRoot("static"), paths.SiteRoot("proxy-tcp"),
	paths.SiteRoot("proxy-unix"), paths.SiteRoot("missing"))

func writeSiteConf(t *testing.T, dir, id, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, id+".conf"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBackfillLocalUpgradesLegacySites(t *testing.T) {
	ctx, st, confDir := legacyBackfillFixture(t)
	report, err := st.BackfillLocal(ctx, confDir)
	if err != nil {
		t.Fatal(err)
	}
	if !report.LocalFiles || report.Versions != 4 || report.Upstreams != 2 {
		t.Fatalf("report = %+v, want local, 4 versions, 2 upstreams", report)
	}
	assertLegacyBackfilled(t, ctx, st)
	assertBackfillIdempotent(t, ctx, st, confDir)
}

func legacyBackfillFixture(t *testing.T) (context.Context, *Store, string) {
	t.Helper()
	st := openMigrated(t, buildOldDB(t, legacyBackfillSites))
	confDir := t.TempDir()
	writeSiteConf(t, confDir, "static", "server { listen 80; server_name static.test; }")
	writeSiteConf(t, confDir, "proxy-tcp",
		"server {\n  location / { proxy_pass http://127.0.0.1:9000; }\n}\n")
	writeSiteConf(t, confDir, "proxy-unix",
		"server {\n  location / { proxy_pass http://unix:/run/php/php8.3-fpm.sock:/; }\n}\n")
	// missing.conf intentionally absent.
	return context.Background(), st, confDir
}

func assertLegacyBackfilled(t *testing.T, ctx context.Context, st *Store) {
	t.Helper()
	static, err := st.CurrentVersion(ctx, "static")
	if err != nil {
		t.Fatal(err)
	}
	if static.Conf != "server { listen 80; server_name static.test; }" {
		t.Fatalf("static version = %+v", static)
	}
	missing, err := st.GetVersion(ctx, "missing", 1)
	if err != nil {
		t.Fatal(err)
	}
	if missing.Status != StatusMissing || missing.Conf != "" {
		t.Fatalf("missing version = %+v", missing)
	}
	tcp, err := st.Get(ctx, "proxy-tcp")
	if err != nil {
		t.Fatal(err)
	}
	if tcp.Upstream != "127.0.0.1:9000" {
		t.Fatalf("tcp upstream = %q", tcp.Upstream)
	}
	tcpVersion, err := st.CurrentVersion(ctx, "proxy-tcp")
	if err != nil {
		t.Fatal(err)
	}
	if tcpVersion.Template != TemplateProxy {
		t.Fatalf("legacy proxy version template = %q, want proxy", tcpVersion.Template)
	}
	unix, err := st.Get(ctx, "proxy-unix")
	if err != nil {
		t.Fatal(err)
	}
	if unix.Upstream != "unix:/run/php/php8.3-fpm.sock" {
		t.Fatalf("unix upstream = %q", unix.Upstream)
	}
	for _, id := range []string{"static", "proxy-tcp", "proxy-unix", "missing"} {
		list, err := st.ListVersions(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 {
			t.Fatalf("%s versions = %d, want 1", id, len(list))
		}
	}
}

func assertBackfillIdempotent(t *testing.T, ctx context.Context, st *Store, confDir string) {
	t.Helper()
	// The second pass is a no-op: no duplicate versions, no rewritten rows.
	before, err := st.Get(ctx, "proxy-tcp")
	if err != nil {
		t.Fatal(err)
	}
	report, err := st.BackfillLocal(ctx, confDir)
	if err != nil {
		t.Fatal(err)
	}
	if report.Versions != 0 || report.Upstreams != 0 {
		t.Fatalf("second backfill = %+v, want 0/0", report)
	}
	after, err := st.Get(ctx, "proxy-tcp")
	if err != nil {
		t.Fatal(err)
	}
	if after.Upstream != before.Upstream {
		t.Fatalf("idempotent backfill changed upstream: %q -> %q", before.Upstream, after.Upstream)
	}
	list, err := st.ListVersions(ctx, "proxy-tcp")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("idempotent backfill added a version: %d", len(list))
	}
}

func TestBackfillLocalSkipsVersionFilesWhenNoLocalDir(t *testing.T) {
	ctx := context.Background()
	st := openMigrated(t, buildOldDB(t, oneSite))
	report, err := st.BackfillLocal(ctx, filepath.Join(t.TempDir(), "no-local-site-conf"))
	if err != nil {
		t.Fatal(err)
	}
	if report.LocalFiles || report.Versions != 0 || report.Upstreams != 0 {
		t.Fatalf("remote-style report = %+v, want local=false and 0/0", report)
	}
	list, err := st.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("remote-style backfill wrote versions: %+v", list)
	}
}
