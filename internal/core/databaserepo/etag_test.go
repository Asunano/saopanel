package databaserepo_test

// The validator strings: `db:` for the server (the parent If-Match value of
// every child write) and `database:` for the schema row (display only).

import (
	"context"
	"testing"

	"saopanel/internal/core/databaserepo"
)

// TestServerETag pins the contract's DatabaseServer validator (agent-api §7.7).
func TestServerETag(t *testing.T) {
	if got := databaserepo.ServerETag("mariadb", 2); got != `"db:mariadb:2"` {
		t.Errorf("ServerETag = %s, want \"db:mariadb:2\"", got)
	}
	if got := databaserepo.ServerETag("srv", 1); got == databaserepo.ServerETag("srv", 2) {
		t.Errorf("two resource versions yield the same validator: %s", got)
	}
	srv := databaserepo.Server{ID: "mariadb", ResourceVersion: 3}
	if got, want := srv.ETag(), databaserepo.ServerETag("mariadb", 3); got != want {
		t.Errorf("Server.ETag() = %s, want %s", got, want)
	}
}

// TestDatabaseETag pins the child prefix and the id verbatim (a database id
// contains the server id and a colon).
func TestDatabaseETag(t *testing.T) {
	if got := databaserepo.DatabaseETag("mariadb:appdb", 1); got != `"dbserver:mariadb:appdb:1"` {
		t.Errorf("DatabaseETag = %s, want \"database:mariadb:appdb:1\"", got)
	}
	db := databaserepo.Database{ID: "mariadb:appdb", ResourceVersion: 4}
	if got, want := db.ETag(), databaserepo.DatabaseETag("mariadb:appdb", 4); got != want {
		t.Errorf("Database.ETag() = %s, want %s", got, want)
	}
}

// TestETagChangesOnServerUpdate is the end-to-end version: a client holding the
// create validator must see a different one after any successful write.
func TestETagChangesOnServerUpdate(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	srv := mustCreateServer(t, r, "mariadb")
	created := srv.ETag()

	edit := srv
	edit.Listen = "127.0.0.1:3307"
	updated, err := r.UpdateServer(ctx, edit)
	if err != nil {
		t.Fatalf("update server: %v", err)
	}
	if updated.ETag() == created {
		t.Errorf("ETag did not change after update: %s", created)
	}
	if updated.ETag() != `"db:mariadb:2"` {
		t.Errorf("ETag after update = %s, want \"db:mariadb:2\"", updated.ETag())
	}
}
