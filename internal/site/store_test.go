package site

// The store's own rules, on a real database: migration 0014 has to have run,
// timestamps have to survive the round trip, and one domain can belong to one
// site.

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/paths"
	"saopanel/internal/store/writer"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("open writer: %v", err)
	}
	w.Start(context.Background())
	t.Cleanup(func() {
		w.Close()
		db.Close()
	})
	return NewStore(db.SQL(), w, nil)
}

// TestSaveAndGet: the row round-trips, including the domain list, which is a
// JSON column and the easiest thing to lose silently.
func TestSaveAndGet(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	v, err := Normalize(Site{
		ID: "blog", Name: "博客", Category: "客户项目",
		Domains: []string{"example.com", "www.example.com"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	v.TLS = true
	v.ForceHTTPS = true
	saved, err := st.Save(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedAt.IsZero() || saved.UpdatedAt.IsZero() {
		t.Fatal("timestamps were not filled")
	}
	got, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "博客" || got.Category != "客户项目" || len(got.Domains) != 2 ||
		got.Root != paths.SiteRoot("blog") || got.Listen != 80 {
		t.Fatalf("round trip lost a field: %+v", got)
	}
	if got.Runtime != RuntimeStatic {
		t.Fatalf("runtime = %q", got.Runtime)
	}
	if !got.TLS || !got.ForceHTTPS || got.HSTS {
		t.Fatalf("TLS switches did not round-trip: tls=%v force_https=%v hsts=%v",
			got.TLS, got.ForceHTTPS, got.HSTS)
	}
}

// TestSaveUpdatesCategory: the category belongs to the row, so an upsert has
// to overwrite it rather than leave the first label behind.
func TestSaveUpdatesCategory(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	v, err := Normalize(Site{
		ID: "blog", Domains: []string{"example.com"}, Category: "客户项目",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.Save(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	v.Category = "内部工具"
	second, err := st.Save(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	if second.Category != "内部工具" {
		t.Fatalf("category = %q, want 内部工具", second.Category)
	}
	if !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("created_at moved: %v -> %v", first.CreatedAt, second.CreatedAt)
	}
	got, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Category != "内部工具" {
		t.Fatalf("stored category = %q, want 内部工具", got.Category)
	}
}

// TestSiteSnapshotCarriesCategory: backup and trash store the Site as JSON.
// The label has to survive that round trip without a second column.
func TestSiteSnapshotCarriesCategory(t *testing.T) {
	v := Site{ID: "blog", Name: "博客", Category: "客户项目"}
	got, err := ParseSiteSnapshot(SiteSnapshot(v))
	if err != nil {
		t.Fatal(err)
	}
	if got.Category != "客户项目" {
		t.Fatalf("category = %q, want 客户项目", got.Category)
	}
	old, err := ParseSiteSnapshot(`{"id":"blog","name":"博客"}`)
	if err != nil {
		t.Fatal(err)
	}
	if old.Category != DefaultCategory {
		t.Fatalf("old snapshot category = %q, want %q", old.Category, DefaultCategory)
	}
}

// TestSaveAndGetPHPVersion pins the S4 fix: php_version is part of the row,
// not a value that exists only for the request that created the site.
func TestSaveAndGetPHPVersion(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	v, err := Normalize(Site{
		ID: "app", Domains: []string{"app.example"},
		Runtime: RuntimePHP, PHPVersion: "8.3",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(ctx, v); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, "app")
	if err != nil {
		t.Fatal(err)
	}
	if got.Runtime != RuntimePHP || got.PHPVersion != "8.3" {
		t.Fatalf("runtime=%q php_version=%q", got.Runtime, got.PHPVersion)
	}
}

// TestSaveIsAnUpsert: the second save of the same id must not fail, and must
// keep created_at where it was.
func TestSaveIsAnUpsert(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	first, err := st.Save(ctx, Site{ID: "blog", Name: "a", Domains: []string{"a.example"}, Root: paths.SiteRoot("blog"), Runtime: RuntimeStatic, Listen: 80})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.Save(ctx, Site{ID: "blog", Name: "b", Domains: []string{"b.example"}, Root: paths.SiteRoot("blog"), Runtime: RuntimeStatic, Listen: 80})
	if err != nil {
		t.Fatalf("second save: %v", err)
	}
	if !second.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("created_at moved: %v -> %v", first.CreatedAt, second.CreatedAt)
	}
	list, err := st.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "b" {
		t.Fatalf("list = %+v", list)
	}
}

// TestDomainOwnerSkipsItself: an update must not report its own domains as
// taken, or every save of an existing site fails with domain_taken.
func TestDomainOwnerSkipsItself(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if _, err := st.Save(ctx, Site{ID: "blog", Name: "a", Domains: []string{"a.example"}, Root: paths.SiteRoot("blog"), Runtime: RuntimeStatic, Listen: 80}); err != nil {
		t.Fatal(err)
	}
	owner, err := st.DomainOwner(ctx, "a.example", "blog")
	if err != nil {
		t.Fatal(err)
	}
	if owner != "" {
		t.Fatalf("own domain reported as owned by %q", owner)
	}
	owner, err = st.DomainOwner(ctx, "a.example", "other")
	if err != nil {
		t.Fatal(err)
	}
	if owner != "blog" {
		t.Fatalf("owner = %q, want blog", owner)
	}
}

// TestGetUnknownIsErrNotFound: the HTTP layer maps that one to 404; anything
// else becomes a 500 that hides a missing site behind "internal error".
func TestGetUnknownIsErrNotFound(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.Get(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestDeleteRemovesTheRowOnly: the store has no filesystem access at all, which
// is the structural half of "delete never touches the site's files".
func TestDeleteRemovesTheRowOnly(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	if _, err := st.Save(ctx, Site{ID: "blog", Name: "a", Domains: []string{"a.example"}, Root: paths.SiteRoot("blog"), Runtime: RuntimeStatic, Listen: 80}); err != nil {
		t.Fatal(err)
	}
	if err := st.Delete(ctx, "blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Get(ctx, "blog"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestSaveAndGetProxyUpstream pins the S5 fix: proxy_pass comes from the row,
// not only from the request that created it.
func TestSaveAndGetProxyUpstream(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	v, err := Normalize(Site{
		ID: "proxy", Domains: []string{"proxy.example"},
		Runtime: RuntimeProxy, Upstream: "127.0.0.1:9000",
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Save(ctx, v); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, "proxy")
	if err != nil {
		t.Fatal(err)
	}
	if got.Runtime != RuntimeProxy || got.Upstream != "127.0.0.1:9000" {
		t.Fatalf("runtime=%q upstream=%q", got.Runtime, got.Upstream)
	}
}
