package database

import (
	"context"
	"testing"
)

func TestServerStoreUpsert(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	srv := Server{
		ID: "mariadb", NodeID: localNodeID, Engine: engineMySQL, Listen: "/run/mariadb.sock",
		ManagementMode: managementManaged, AppID: "mariadb",
		AdminSecretRef: serverSecretRef("mariadb"),
		Capabilities:   []string{"mysql", "mariadb"}, State: serverStateRunning,
	}
	if err := h.module.servers.UpsertServer(ctx, srv); err != nil {
		t.Fatalf("upsert server: %v", err)
	}
	got, err := h.module.servers.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get server: %v", err)
	}
	if !got.HasAdminSecret || got.ManagementMode != managementManaged ||
		got.AuthMode != authModeSecret || len(got.Capabilities) != 2 ||
		got.NodeID != localNodeID {
		t.Fatalf("server = %+v", got)
	}
	created := got.CreatedAt
	srv.Version = "11.4"
	srv.Capabilities = []string{"mysql"}
	srv.AuthMode = authModeSocket
	srv.AdminSecretRef = ""
	if err := h.module.servers.UpsertServer(ctx, srv); err != nil {
		t.Fatalf("update server: %v", err)
	}
	got, err = h.module.servers.GetServer(ctx, "mariadb")
	if err != nil {
		t.Fatalf("get updated server: %v", err)
	}
	if got.Version != "11.4" || !got.CreatedAt.Equal(created) ||
		got.HasAdminSecret || got.AuthMode != authModeSocket {
		t.Fatalf("updated server = %+v", got)
	}
}

func TestServerStoreDatabaseCatalog(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	if err := h.module.servers.UpsertServer(ctx, Server{
		ID: "mariadb", Engine: engineMySQL, Listen: "/run/mariadb.sock",
		ManagementMode: managementManaged, AuthMode: authModeSocket,
	}); err != nil {
		t.Fatalf("insert server: %v", err)
	}
	db, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: serverDatabaseID("mariadb", "appdb"), ServerID: "mariadb",
		Name: "appdb", Charset: "utf8mb4",
	})
	if err != nil {
		t.Fatalf("upsert database: %v", err)
	}
	if db.State != databaseStateReady {
		t.Fatalf("database state = %s", db.State)
	}
	// Catalog reconciliation does not know the charset. It must not erase what
	// the create path recorded.
	if _, err := h.module.servers.UpsertDatabase(ctx, Database{
		ID: db.ID, ServerID: "mariadb", Name: "appdb", SizeBytes: 42,
	}); err != nil {
		t.Fatalf("reconcile database: %v", err)
	}
	databases, err := h.module.servers.ListDatabases(ctx, "mariadb")
	if err != nil {
		t.Fatalf("list databases: %v", err)
	}
	if len(databases) != 1 || databases[0].Charset != "utf8mb4" || databases[0].SizeBytes != 42 {
		t.Fatalf("databases = %+v", databases)
	}
}
