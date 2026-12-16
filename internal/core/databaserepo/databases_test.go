package databaserepo_test

// The schema row: defaults, the unique (node, server, name) key that surfaces
// as ErrExists, and the delete that leaves retained backups alone.

import (
	"context"
	"testing"

	"saopanel/internal/core/databaserepo"
)

// TestCreateDatabaseStoresDefinition pins the repository-owned fields and that
// the row names its server.
func TestCreateDatabaseStoresDefinition(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")

	out, err := r.CreateDatabase(ctx, sampleDatabase("mariadb:appdb", "mariadb", "appdb"))
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	if out.ResourceVersion != 1 {
		t.Errorf("ResourceVersion = %d, want 1", out.ResourceVersion)
	}
	if !out.CreatedAt.Equal(clockStart) || !out.UpdatedAt.Equal(clockStart) {
		t.Errorf("timestamps = %v/%v, want the injected %v",
			out.CreatedAt, out.UpdatedAt, clockStart)
	}
	if out.ETag() != `"dbserver:mariadb:appdb:1"` {
		t.Errorf("ETag = %s, want \"database:mariadb:appdb:1\"", out.ETag())
	}

	stored, err := r.GetDatabase(ctx, "mariadb:appdb")
	if err != nil {
		t.Fatalf("get database: %v", err)
	}
	if stored.ServerID != "mariadb" || stored.Name != "appdb" ||
		stored.Charset != "utf8mb4" || stored.Purpose != "site" {
		t.Errorf("stored database = %+v, want the definition back verbatim", stored)
	}
	if n := countRows(t, db, "sp_databases"); n != 1 {
		t.Errorf("%d database rows, want 1", n)
	}
	assertNodeID(t, db, "sp_databases", "mariadb:appdb")
}

// TestCreateDatabaseDuplicateNameIsErrExists covers both unique keys: the id and
// the (node, server, name) name. The same name on another server is legal.
func TestCreateDatabaseDuplicateNameIsErrExists(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	mustCreateServer(t, r, "postgres")
	mustCreateDatabase(t, r, "mariadb", "appdb")

	// A different id for the same name on the same server.
	if _, err := r.CreateDatabase(ctx, sampleDatabase("mariadb:appdb-2", "mariadb", "appdb")); err == nil {
		t.Fatal("duplicate name on one server succeeded, want ErrExists")
	} else {
		wantErr(t, err, databaserepo.ErrExists)
	}
	if n := countRows(t, db, "sp_databases"); n != 1 {
		t.Errorf("%d database rows after a duplicate name, want 1", n)
	}

	// The same id reused for another name is a primary-key collision.
	if _, err := r.CreateDatabase(ctx, sampleDatabase("mariadb:appdb", "mariadb", "logs")); err == nil {
		t.Fatal("duplicate id succeeded, want ErrExists")
	} else {
		wantErr(t, err, databaserepo.ErrExists)
	}

	// The same name on another server is a different schema.
	if _, err := r.CreateDatabase(ctx, sampleDatabase("postgres:appdb", "postgres", "appdb")); err != nil {
		t.Fatalf("same name on another server: %v, want it to be allowed", err)
	}
	if n := countRows(t, db, "sp_databases"); n != 2 {
		t.Errorf("%d database rows, want 2", n)
	}
}

// TestCreateDatabaseRejectsBadInput covers the fields a schema row must state.
func TestCreateDatabaseRejectsBadInput(t *testing.T) {
	cases := []struct {
		name string
		row  databaserepo.Database
	}{
		{"missing id", databaserepo.Database{ServerID: "srv", Name: "appdb"}},
		{"id with a space", databaserepo.Database{ID: "a b", ServerID: "srv", Name: "appdb"}},
		{"missing server id", databaserepo.Database{ID: "srv:appdb", Name: "appdb"}},
		{"empty name", databaserepo.Database{ID: "srv:appdb", ServerID: "srv", Name: "  "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, db, _ := newRepo(t)
			if _, err := r.CreateDatabase(context.Background(), tc.row); err == nil {
				t.Fatal("create succeeded, want a validation error")
			}
			if n := countRows(t, db, "sp_databases"); n != 0 {
				t.Errorf("%d database rows after a rejected create, want 0", n)
			}
		})
	}
}

// TestGetDatabaseNotFound keeps an unknown id a typed 404.
func TestGetDatabaseNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	_, err := r.GetDatabase(context.Background(), "ghost:appdb")
	wantErr(t, err, databaserepo.ErrNotFound)
}

// TestListDatabasesOrderAndScope pins the per-server filter and the name order.
func TestListDatabasesOrderAndScope(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	mustCreateServer(t, r, "postgres")
	mustCreateDatabase(t, r, "mariadb", "zeta")
	mustCreateDatabase(t, r, "mariadb", "alpha")
	mustCreateDatabase(t, r, "postgres", "beta")

	mariadb, err := r.ListDatabases(ctx, "mariadb")
	if err != nil {
		t.Fatalf("list mariadb databases: %v", err)
	}
	if len(mariadb) != 2 || mariadb[0].Name != "alpha" || mariadb[1].Name != "zeta" {
		t.Errorf("mariadb list = %+v, want alpha, zeta", mariadb)
	}
	postgres, err := r.ListDatabases(ctx, "postgres")
	if err != nil {
		t.Fatalf("list postgres databases: %v", err)
	}
	if len(postgres) != 1 || postgres[0].Name != "beta" {
		t.Errorf("postgres list = %+v, want only beta", postgres)
	}
	none, err := r.ListDatabases(ctx, "sqlite")
	if err != nil {
		t.Fatalf("list empty server: %v", err)
	}
	if none == nil || len(none) != 0 {
		t.Errorf("empty server list = %#v, want a non-nil empty slice", none)
	}
}

// TestDeleteDatabaseLeavesBackups removes the schema row, keeps the retained
// dump, and makes a repeated delete a 404.
func TestDeleteDatabaseLeavesBackups(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")
	dbRow := mustCreateDatabase(t, r, "mariadb", "appdb")
	backup := mustCreateBackup(t, r, dbRow.ID, "nightly.sql")

	if err := r.DeleteDatabase(ctx, dbRow.ID); err != nil {
		t.Fatalf("delete database: %v", err)
	}
	if _, err := r.GetDatabase(ctx, dbRow.ID); err == nil {
		t.Fatal("get after delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
	if _, err := r.GetBackup(ctx, backup.ID); err != nil {
		t.Errorf("backup gone after its database was deleted: %v", err)
	}
	if err := r.DeleteDatabase(ctx, dbRow.ID); err == nil {
		t.Fatal("repeated delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
}
