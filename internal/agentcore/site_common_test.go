package agentcore

// The shared proxy map is derived from the site directory. These tests pin the
// transitions that matter: the first proxy creates it, deleting one of two keeps
// it, deleting the last removes it, and a rollback restores it with the site.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sitemodel "saopanel/internal/site"
)

func commonPath(m *SiteManager) string {
	return filepath.Join(m.opts.ConfDir, proxyCommonFile)
}

func proxyConf(id string) string {
	return "server {\n" +
		"    listen 80;\n" +
		"    server_name " + id + ".example;\n" +
		"    location / {\n" +
		"        proxy_pass http://127.0.0.1:9000;\n" +
		"        proxy_set_header Connection $connection_upgrade;\n" +
		"    }\n" +
		"}\n"
}

func applyConf(t *testing.T, m *SiteManager, id, conf string) {
	t.Helper()
	if res := m.Apply(context.Background(), SiteApplyRequest{ID: id, Conf: conf}); !res.OK {
		t.Fatalf("apply %s: %+v", id, res)
	}
}

func requireCommon(t *testing.T, m *SiteManager, want bool) {
	t.Helper()
	data, err := os.ReadFile(commonPath(m))
	if !want {
		if !os.IsNotExist(err) {
			t.Fatalf("%s should be absent, err=%v data=%q", proxyCommonFile, err, data)
		}
		return
	}
	if err != nil {
		t.Fatalf("read %s: %v", proxyCommonFile, err)
	}
	if string(data) != sitemodel.ProxyCommonConf {
		t.Fatalf("%s = %q, want ProxyCommonConf", proxyCommonFile, data)
	}
}

func TestFirstProxyWritesCommon(t *testing.T) {
	m, _, _ := newTestSite(t)
	applyConf(t, m, "p1", proxyConf("p1"))
	requireCommon(t, m, true)
}

func TestProxyCommonSurvivesDeletingOneOfTwo(t *testing.T) {
	m, _, _ := newTestSite(t)
	applyConf(t, m, "p1", proxyConf("p1"))
	applyConf(t, m, "p2", proxyConf("p2"))

	if res := m.Delete(context.Background(), "p1"); !res.OK {
		t.Fatalf("delete p1: %+v", res)
	}
	requireCommon(t, m, true)
}

func TestProxyCommonRemovedWithLastProxy(t *testing.T) {
	m, _, _ := newTestSite(t)
	applyConf(t, m, "p1", proxyConf("p1"))
	applyConf(t, m, "p2", proxyConf("p2"))

	for _, id := range []string{"p1", "p2"} {
		if res := m.Delete(context.Background(), id); !res.OK {
			t.Fatalf("delete %s: %+v", id, res)
		}
	}
	requireCommon(t, m, false)
}

func TestStaticOnlyDoesNotWriteCommon(t *testing.T) {
	m, _, _ := newTestSite(t)
	applyConf(t, m, "static", "server { listen 80; }\n")
	requireCommon(t, m, false)
}

func TestArchiveAndUnarchiveSyncProxyCommon(t *testing.T) {
	m, _, _ := newTestSite(t)
	applyConf(t, m, "p1", proxyConf("p1"))
	applyConf(t, m, "p2", proxyConf("p2"))

	if res := m.Archive(context.Background(), "p1"); !res.OK {
		t.Fatalf("archive p1: %+v", res)
	}
	requireCommon(t, m, true)

	if res := m.Archive(context.Background(), "p2"); !res.OK {
		t.Fatalf("archive p2: %+v", res)
	}
	requireCommon(t, m, false)

	if res := m.Unarchive(context.Background(), "p2"); !res.OK {
		t.Fatalf("unarchive p2: %+v", res)
	}
	requireCommon(t, m, true)
}

func TestProxyCommonRestoredWhenDeleteRollsBack(t *testing.T) {
	m, fake, _ := newTestSite(t)
	applyConf(t, m, "p1", proxyConf("p1"))
	// The apply consumed one -t. The next -t fails, and the post-restore -t
	// passes, which is the rollback path.
	fake.failTest = 2

	res := m.Delete(context.Background(), "p1")
	if res.OK || !res.Restored || res.Code != "nginx_test_failed" {
		t.Fatalf("delete result = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(m.opts.ConfDir, "p1.conf")); err != nil {
		t.Fatalf("the site file was not restored: %v", err)
	}
	requireCommon(t, m, true)
}

func TestProxyCommonIgnoresItsOwnMarker(t *testing.T) {
	m, _, _ := newTestSite(t)
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(commonPath(m), []byte(sitemodel.ProxyCommonConf), 0o644); err != nil {
		t.Fatal(err)
	}
	applyConf(t, m, "static", "server { listen 80; }\n")
	requireCommon(t, m, false)
}

func TestProxyCommonDetectionUsesTheActualSiteFiles(t *testing.T) {
	m, _, _ := newTestSite(t)
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.opts.ConfDir, "p1.conf"), []byte(proxyConf("p1")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := m.syncProxyCommon(); err != nil {
		t.Fatal(err)
	}
	requireCommon(t, m, true)
}

func TestProxyCommonMarkerIsTheConnectionVariable(t *testing.T) {
	if !strings.Contains(sitemodel.ProxyCommonConf, proxyMarker) {
		t.Fatalf("ProxyCommonConf does not define %s", proxyMarker)
	}
}
