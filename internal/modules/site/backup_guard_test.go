package site

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
)

func TestCheckBackupSiteRejectsIncompleteProxy(t *testing.T) {
	err := checkBackupSite(sitemodel.Site{ID: "proxy", Runtime: sitemodel.RuntimeProxy})
	if err == nil {
		t.Fatal("proxy without upstream accepted")
	}
	coded, ok := err.(interface{ Code() string })
	if !ok || coded.Code() != CodeBackupSiteIncomplete {
		t.Fatalf("error = %v, want %s", err, CodeBackupSiteIncomplete)
	}
	if err := checkBackupSite(sitemodel.Site{
		ID: "proxy", Runtime: sitemodel.RuntimeProxy, Upstream: "127.0.0.1:9000",
	}); err != nil {
		t.Fatalf("complete proxy rejected: %v", err)
	}
	if err := checkBackupSite(sitemodel.Site{ID: "static", Runtime: sitemodel.RuntimeStatic}); err != nil {
		t.Fatalf("static site rejected: %v", err)
	}
}

type incompleteProxyStore struct{ site sitemodel.Site }

func (s incompleteProxyStore) Save(context.Context, sitemodel.Site) (sitemodel.Site, error) {
	panic("unexpected Save")
}
func (s incompleteProxyStore) Get(context.Context, string) (sitemodel.Site, error) {
	return s.site, nil
}
func (s incompleteProxyStore) List(context.Context) ([]sitemodel.Site, error) {
	return []sitemodel.Site{s.site}, nil
}
func (incompleteProxyStore) Delete(context.Context, string) error { panic("unexpected Delete") }
func (incompleteProxyStore) DomainOwner(context.Context, string, string) (string, error) {
	return "", nil
}

func TestCreateBackupRejectsIncompleteProxyBeforeCatalog(t *testing.T) {
	dir := t.TempDir()
	confDir := filepath.Join(dir, "site-conf")
	if err := os.MkdirAll(confDir, 0o700); err != nil {
		t.Fatal(err)
	}
	site := sitemodel.Site{ID: "proxy", Name: "Proxy", Domains: []string{"proxy.test"},
		Root: filepath.Join(dir, "www", "proxy"), Runtime: sitemodel.RuntimeProxy, Listen: 80}
	if err := os.WriteFile(filepath.Join(confDir, "proxy.conf"),
		[]byte("server { location / { proxy_pass http://127.0.0.1:9000; } }"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(Deps{
		Store:     incompleteProxyStore{site: site},
		ConfDir:   confDir,
		WebRoot:   filepath.Join(dir, "www"),
		BackupDir: filepath.Join(dir, "backups"),
		Node:      "local",
	})
	// The guard runs before the queue/catalog is touched; a non-nil queue is
	// enough to pass localBackups, and no job is submitted on this path.
	m.jobs = &jobs.Service{}
	_, err := m.CreateBackup(context.Background(), "proxy", "admin", "site.backup", "", false)
	if err == nil {
		t.Fatal("incomplete proxy backup accepted")
	}
	coded, ok := err.(interface{ Code() string })
	if !ok || coded.Code() != CodeBackupSiteIncomplete {
		t.Fatalf("error = %v, want %s", err, CodeBackupSiteIncomplete)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "backups")); !os.IsNotExist(statErr) {
		t.Fatalf("backup directory was created before the guard: %v", statErr)
	}
}
