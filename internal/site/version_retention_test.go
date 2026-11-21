package site

// The version history's rules on a real database, part two: the retention
// rules and the backfill.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestPruneVersionsKeepsTheCurrent: the site keeps twenty versions, and the
// one it is serving is never among the ones that go.
func TestPruneVersionsKeepsTheCurrent(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")

	for i := 0; i < 25; i++ {
		p := pending(t, st, "blog", "server { v"+string(rune('a'+i%26))+"; }")
		if _, err := st.CommitVersion(ctx, "blog", p.Version); err != nil {
			t.Fatalf("commit v%d: %v", p.Version, err)
		}
	}
	if err := st.PruneVersions(ctx, "blog"); err != nil {
		t.Fatalf("prune: %v", err)
	}
	list, err := st.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != MaxVersionsPerSite {
		t.Fatalf("versions = %d, want %d", len(list), MaxVersionsPerSite)
	}
	cur, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("the current version was pruned away: %v", err)
	}
	if cur.Version != 25 {
		t.Fatalf("current version = %d, want 25", cur.Version)
	}
	// The survivors are the newest ones, not an arbitrary twenty.
	if list[len(list)-1].Version != 6 {
		t.Fatalf("the oldest survivor is v%d, want v6", list[len(list)-1].Version)
	}
}

// TestBackfillGivesEveryOldSiteAVersion: a site that existed before the
// version table gets version 1 carrying what it is serving.
func TestBackfillGivesEveryOldSiteAVersion(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")
	saveSite(t, st, "shop")

	read := func(id string) (string, bool) {
		if id == "blog" {
			return "server { blog; }", true
		}
		return "", false
	}
	count, err := st.BackfillSiteVersions(ctx, read)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if count != 2 {
		t.Fatalf("backfilled %d sites, want 2", count)
	}

	blog, err := st.CurrentVersion(ctx, "blog")
	if err != nil {
		t.Fatalf("blog has no current version: %v", err)
	}
	if blog.Version != 1 || blog.Conf != "server { blog; }" {
		t.Fatalf("blog's version = %+v, want version 1 with its configuration", blog)
	}
	if blog.SHA256 != SHA256Hex("server { blog; }") {
		t.Fatalf("blog's digest = %q, want the digest of its configuration", blog.SHA256)
	}

	// The site whose file is gone is recorded as missing rather than skipped:
	// it still has to appear in the list.
	shop, err := st.GetVersion(ctx, "shop", 1)
	if err != nil {
		t.Fatalf("shop has no version: %v", err)
	}
	if shop.Status != StatusMissing {
		t.Fatalf("shop's status = %q, want missing", shop.Status)
	}
}

// TestBackfillSkipsSitesThatAlreadyHaveAVersion: the backfill runs at every
// start, and it must not add a second version to a site that has one.
func TestBackfillSkipsSitesThatAlreadyHaveAVersion(t *testing.T) {
	st := newVersionStore(t)
	ctx := context.Background()
	saveSite(t, st, "blog")
	p := pending(t, st, "blog", "server { one; }")
	if _, err := st.CommitVersion(ctx, "blog", p.Version); err != nil {
		t.Fatalf("commit: %v", err)
	}

	count, err := st.BackfillSiteVersions(ctx, func(string) (string, bool) {
		t.Fatal("the reader was called for a site that already has a version")
		return "", false
	})
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if count != 0 {
		t.Fatalf("backfilled %d sites, want 0", count)
	}
	list, err := st.ListVersions(ctx, "blog")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("versions = %d, want 1", len(list))
	}
}

// TestGetVersionUnknownIsErrVersionNotFound: the API maps this one to 404.
func TestGetVersionUnknownIsErrVersionNotFound(t *testing.T) {
	st := newVersionStore(t)
	_, err := st.GetVersion(context.Background(), "blog", 3)
	if !errors.Is(err, ErrVersionNotFound) {
		t.Fatalf("err = %v, want ErrVersionNotFound", err)
	}
}

// isUniqueViolation reports whether an error is SQLite's unique constraint
// failure.
//
// The driver does not export a typed error for it, so the message is what
// there is: SQLite always words this one the same way.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
