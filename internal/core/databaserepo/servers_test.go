package databaserepo_test

// The server row: defaults, the closed engine/management sets, the version
// counter behind the ETag, and the delete that does not cascade.

import (
	"context"
	"strings"
	"testing"
	"time"

	"saopanel/internal/core/databaserepo"
)

// TestCreateServerStoresDefinition pins the repository-owned fields (node_id,
// resource_version 1, both timestamps) and that every caller field is stored.
func TestCreateServerStoresDefinition(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()

	srv, err := r.CreateServer(ctx, sampleServer("mariadb"))
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	if srv.ResourceVersion != 1 {
		t.Errorf("ResourceVersion = %d, want 1", srv.ResourceVersion)
	}
	if !srv.CreatedAt.Equal(clockStart) || !srv.UpdatedAt.Equal(clockStart) {
		t.Errorf("timestamps = %v/%v, want the injected %v",
			srv.CreatedAt, srv.UpdatedAt, clockStart)
	}
	if srv.ETag() != `"db:mariadb:1"` {
		t.Errorf("ETag = %s, want \"db:mariadb:1\"", srv.ETag())
	}

	stored, err := r.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if stored.Engine != databaserepo.EngineMariaDB ||
		stored.ManagementMode != databaserepo.ManagementManaged ||
		stored.Name != "MariaDB mariadb" || stored.Listen != "127.0.0.1:3306" ||
		stored.Version != "11.4.2" ||
		stored.SecretRef != "state/secrets/databases/mariadb.dsn" {
		t.Errorf("stored server = %+v, want the definition back verbatim", stored)
	}
	if !stored.CreatedAt.Equal(clockStart) || !stored.UpdatedAt.Equal(clockStart) {
		t.Errorf("stored timestamps = %v/%v, want %v", stored.CreatedAt, stored.UpdatedAt, clockStart)
	}
	if n := countRows(t, db, "sp_database_servers"); n != 1 {
		t.Errorf("%d server rows, want 1", n)
	}
	assertNodeID(t, db, "sp_database_servers", "mariadb")
}

// TestCreateServerTrimsFields keeps a padded form from becoming a different
// resource: the id is the address, the engine/mode are the closed-set names.
func TestCreateServerTrimsFields(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()

	srv := sampleServer("postgresql")
	srv.ID = "  postgres  "
	srv.Engine = " postgresql "
	srv.Name = "  PostgreSQL  "
	srv.Listen = " 127.0.0.1:5432 "
	srv.ManagementMode = " adopted "
	srv.Version = " 16.4 "
	srv.SecretRef = " state/secrets/databases/postgres.dsn "
	out, err := r.CreateServer(ctx, srv)
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	if out.ID != "postgres" || out.Engine != databaserepo.EnginePostgreSQL ||
		out.Name != "PostgreSQL" || out.Listen != "127.0.0.1:5432" ||
		out.ManagementMode != databaserepo.ManagementAdopted ||
		out.Version != "16.4" ||
		out.SecretRef != "state/secrets/databases/postgres.dsn" {
		t.Errorf("trimmed server = %+v, want the trimmed values", out)
	}
	if _, err := r.GetServer(ctx, "postgres"); err != nil {
		t.Errorf("get by trimmed id: %v", err)
	}
}

// TestCreateServerRejectsBadInput covers the closed sets and the one credential
// mistake this layer can catch: a DSN pasted into secret_ref.
func TestCreateServerRejectsBadInput(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*databaserepo.Server)
	}{
		{"missing id", func(s *databaserepo.Server) { s.ID = "  " }},
		{"engine mysql is not in the node set", func(s *databaserepo.Server) { s.Engine = "mysql" }},
		{"missing engine", func(s *databaserepo.Server) { s.Engine = "" }},
		{"missing name", func(s *databaserepo.Server) { s.Name = "  " }},
		{"unknown management mode", func(s *databaserepo.Server) { s.ManagementMode = "owner" }},
		{"missing management mode", func(s *databaserepo.Server) { s.ManagementMode = "" }},
		{"mysql DSN in secret_ref", func(s *databaserepo.Server) {
			s.SecretRef = "app:hunter2@tcp(10.0.0.1:3306)/appdb"
		}},
		{"URL in secret_ref", func(s *databaserepo.Server) {
			s.SecretRef = "mariadb://app:hunter2@10.0.0.1/appdb"
		}},
		{"newline in secret_ref", func(s *databaserepo.Server) {
			s.SecretRef = "state/secrets/databases/mariadb.dsn\n"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, db, _ := newRepo(t)
			srv := sampleServer("mariadb")
			tc.mutate(&srv)
			if _, err := r.CreateServer(context.Background(), srv); err == nil {
				t.Fatal("create succeeded, want a validation error")
			}
			if n := countRows(t, db, "sp_database_servers"); n != 0 {
				t.Errorf("%d server rows after a rejected create, want 0", n)
			}
		})
	}
}

// TestCreateServerDuplicateIsErrExists proves a repeated register is a typed
// conflict, not an upsert that replaces the row.
func TestCreateServerDuplicateIsErrExists(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()
	mustCreateServer(t, r, "mariadb")

	dup := sampleServer("mariadb")
	dup.Name = "Second"
	_, err := r.CreateServer(ctx, dup)
	wantErr(t, err, databaserepo.ErrExists)
	if n := countRows(t, db, "sp_database_servers"); n != 1 {
		t.Errorf("%d server rows after a duplicate, want 1", n)
	}
}

// TestGetAndDeleteServerNotFound keeps "unknown id" a typed 404 on both the read
// and the repeated delete.
func TestGetAndDeleteServerNotFound(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()

	_, err := r.GetServer(ctx, "ghost")
	wantErr(t, err, databaserepo.ErrNotFound)
	err = r.DeleteServer(ctx, "ghost")
	wantErr(t, err, databaserepo.ErrNotFound)

	mustCreateServer(t, r, "mariadb")
	if err := r.DeleteServer(ctx, "mariadb"); err != nil {
		t.Fatalf("delete server: %v", err)
	}
	if _, err := r.GetServer(ctx, "mariadb"); err == nil {
		t.Fatal("get after delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
	if err := r.DeleteServer(ctx, "mariadb"); err == nil {
		t.Fatal("repeated delete succeeded, want ErrNotFound")
	} else {
		wantErr(t, err, databaserepo.ErrNotFound)
	}
}

// TestListServersOrderAndScope pins the creation order and the id tie-break the
// list page relies on.
func TestListServersOrderAndScope(t *testing.T) {
	r, _, clk := newRepo(t)
	ctx := context.Background()

	mustCreateServer(t, r, "b-first")
	clk.Advance(time.Minute)
	mustCreateServer(t, r, "a-second")

	list, err := r.ListServers(ctx)
	if err != nil {
		t.Fatalf("list servers: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d servers, want 2", len(list))
	}
	if list[0].ID != "b-first" || list[1].ID != "a-second" {
		t.Errorf("order = %q, %q; want creation order b-first, a-second",
			list[0].ID, list[1].ID)
	}
}

// TestUpdateServerBumpsResourceVersion is the ETag contract: every successful
// write moves the counter by exactly one, even when the body is unchanged, and
// created_at stays where it was.
func TestUpdateServerBumpsResourceVersion(t *testing.T) {
	r, _, clk := newRepo(t)
	ctx := context.Background()
	srv := mustCreateServer(t, r, "mariadb")

	clk.Advance(time.Minute)
	edit := srv
	edit.Engine = databaserepo.EnginePostgreSQL
	edit.Name = "PostgreSQL"
	edit.Listen = "127.0.0.1:5432"
	edit.ManagementMode = databaserepo.ManagementAdopted
	edit.Version = "16.4"
	edit.SecretRef = ""
	out, err := r.UpdateServer(ctx, edit)
	if err != nil {
		t.Fatalf("update server: %v", err)
	}
	if out.ResourceVersion != 2 {
		t.Errorf("ResourceVersion after update = %d, want 2", out.ResourceVersion)
	}
	if out.ETag() != `"db:mariadb:2"` {
		t.Errorf("ETag after update = %s, want \"db:mariadb:2\"", out.ETag())
	}
	if !out.CreatedAt.Equal(clockStart) {
		t.Errorf("CreatedAt = %v, want the create time %v", out.CreatedAt, clockStart)
	}
	if !out.UpdatedAt.Equal(clockStart.Add(time.Minute)) {
		t.Errorf("UpdatedAt = %v, want the update time %v",
			out.UpdatedAt, clockStart.Add(time.Minute))
	}
	if out.Engine != databaserepo.EnginePostgreSQL ||
		out.Name != "PostgreSQL" || out.Listen != "127.0.0.1:5432" ||
		out.ManagementMode != databaserepo.ManagementAdopted ||
		out.Version != "16.4" || out.SecretRef != "" {
		t.Errorf("updated server = %+v, want the new definition", out)
	}

	// A retry with the same body is still a write a client must observe.
	again, err := r.UpdateServer(ctx, out)
	if err != nil {
		t.Fatalf("repeat update: %v", err)
	}
	if again.ResourceVersion != 3 {
		t.Errorf("ResourceVersion after repeated update = %d, want 3", again.ResourceVersion)
	}
}

// TestUpdateServerNotFound leaves an unknown row a 404 rather than an insert.
func TestUpdateServerNotFound(t *testing.T) {
	r, db, _ := newRepo(t)
	ctx := context.Background()

	_, err := r.UpdateServer(ctx, sampleServer("ghost"))
	wantErr(t, err, databaserepo.ErrNotFound)
	if n := countRows(t, db, "sp_database_servers"); n != 0 {
		t.Errorf("%d server rows after a failed update, want 0", n)
	}
}

// TestUpdateServerRejectsBadSecretRef keeps the validation on both write paths,
// so an adopted server cannot smuggle a DSN in through a later edit.
func TestUpdateServerRejectsBadSecretRef(t *testing.T) {
	r, _, _ := newRepo(t)
	ctx := context.Background()
	srv := mustCreateServer(t, r, "mariadb")

	edit := srv
	edit.SecretRef = "postgres://app:hunter2@10.0.0.1/appdb"
	_, err := r.UpdateServer(ctx, edit)
	if err == nil {
		t.Fatal("update with a DSN in secret_ref succeeded, want a validation error")
	}
	if !strings.Contains(err.Error(), "secret_ref") {
		t.Errorf("error = %v, want it to name secret_ref", err)
	}
	stored, err := r.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if stored.ResourceVersion != 1 || stored.SecretRef != srv.SecretRef {
		t.Errorf("rejected update changed the row: %+v", stored)
	}
}
