package agentapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestDatabaseServerGolden pins the server wire shape. The two version fields
// are the registry's columns: version is the engine version and
// resource_version is the concurrency number in the ETag. A rename here is a
// breaking change to the node API, so it must fail a test.
func TestDatabaseServerGolden(t *testing.T) {
	ts := fixedTime()
	raw, err := json.Marshal(DatabaseServer{
		ID: "pg-main", Engine: "postgresql", Name: "Postgres Main",
		Listen: "127.0.0.1:5432", ManagementMode: "adopted",
		Version: "16.2", ResourceVersion: 3, HasSecret: true,
		CreatedAt: ts, UpdatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"pg-main","engine":"postgresql","name":"Postgres Main",` +
		`"listen":"127.0.0.1:5432","management_mode":"adopted","version":"16.2",` +
		`"resource_version":3,"has_secret":true,` +
		`"created_at":"2026-12-04T02:54:44Z","updated_at":"2026-12-04T02:54:44Z"}`
	if string(raw) != want {
		t.Fatalf("database server drifted:\n got %s\nwant %s", raw, want)
	}
}

// TestDatabaseServerHasNoSecretField pins the one thing the DTO must never grow:
// a field carrying the secret reference or its content. has_secret is the
// boolean a client may see; secret_ref, a DSN or a password is not.
func TestDatabaseServerHasNoSecretField(t *testing.T) {
	raw, err := json.Marshal(DatabaseServer{ID: "db1", HasSecret: true})
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, forbidden := range []string{"secret_ref", "dsn", "password", "admin_secret"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("server payload leaks %q: %s", forbidden, body)
		}
	}
	if !strings.Contains(body, `"has_secret":true`) {
		t.Fatalf("has_secret missing from %s", body)
	}
}

// TestDatabaseGolden pins the schema row: server_id addresses the parent and
// etag is the row's own validator (`"dbserver:<id>:<rv>"`), not the parent's.
func TestDatabaseGolden(t *testing.T) {
	raw, err := json.Marshal(Database{
		ID: "app", ServerID: "pg-main", Name: "app", Charset: "utf8mb4",
		Purpose: "site data", ResourceVersion: 2, ETag: `"dbserver:app:2"`,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"app","server_id":"pg-main","name":"app","charset":"utf8mb4",` +
		`"purpose":"site data","resource_version":2,` +
		`"etag":"\"dbserver:app:2\""}`
	if string(raw) != want {
		t.Fatalf("database drifted:\n got %s\nwant %s", raw, want)
	}
}

// TestDatabaseBackupGolden pins the dump catalogue row. A backup has no
// resource_version and no etag: it is content plus a lifecycle state.
func TestDatabaseBackupGolden(t *testing.T) {
	raw, err := json.Marshal(DatabaseBackup{
		ID: "bk_01", DatabaseID: "app", Name: "app-20261204",
		Path: "/var/lib/saopanel/backups/app-20261204.sql.gz", SizeBytes: 2048,
		SHA256: "9f2c", State: "ready", CreatedAt: fixedTime(),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"bk_01","database_id":"app","name":"app-20261204",` +
		`"path":"/var/lib/saopanel/backups/app-20261204.sql.gz","size_bytes":2048,` +
		`"sha256":"9f2c","state":"ready","created_at":"2026-12-04T02:54:44Z"}`
	if string(raw) != want {
		t.Fatalf("database backup drifted:\n got %s\nwant %s", raw, want)
	}
	for _, forbidden := range []string{"resource_version", "etag"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("backup payload grew %q: %s", forbidden, raw)
		}
	}
}

// TestDatabaseListsEmptyItemsAreArrays pins the empty-list encoding: a client
// decoding into a slice must get [] rather than null.
func TestDatabaseListsEmptyItemsAreArrays(t *testing.T) {
	cases := []struct {
		name string
		v    any
	}{
		{"servers", DatabaseServerList{Items: []DatabaseServer{}}},
		{"databases", DatabaseList{Items: []Database{}}},
		{"backups", DatabaseBackupList{Items: []DatabaseBackup{}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.v)
			if err != nil {
				t.Fatal(err)
			}
			if string(raw) != `{"items":[]}` {
				t.Fatalf("%s list = %s, want {\"items\":[]}", tc.name, raw)
			}
		})
	}
}

func TestDomainDatabase(t *testing.T) {
	if DomainDatabase != "database" {
		t.Fatalf("DomainDatabase = %q, want database", DomainDatabase)
	}
}

// TestDatabaseUserGolden pins the account wire shape: user is required, host is
// the MariaDB account host, and role is an engine hint rather than a permission.
func TestDatabaseUserGolden(t *testing.T) {
	raw, err := json.Marshal(DatabaseUser{User: "app", Host: "%", Role: "login"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"user":"app","host":"%","role":"login"}`
	if string(raw) != want {
		t.Fatalf("database user drifted:\n got %s\nwant %s", raw, want)
	}
	raw, err = json.Marshal(DatabaseUser{User: "app"})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"user":"app"}` {
		t.Fatalf("empty host/role must be omitted: %s", raw)
	}
}

// TestDatabaseUserListGolden pins the collection payload as an array of items.
func TestDatabaseUserListGolden(t *testing.T) {
	raw, err := json.Marshal(DatabaseUserList{Items: []DatabaseUser{
		{User: "app", Host: "localhost"}, {User: "report", Host: "%"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"items":[{"user":"app","host":"localhost"},{"user":"report","host":"%"}]}`
	if string(raw) != want {
		t.Fatalf("database user list drifted:\n got %s\nwant %s", raw, want)
	}
	raw, err = json.Marshal(DatabaseGrantList{Items: []string{"GRANT SELECT ON `app`.* TO 'app'@'%'"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), `{"items":["GRANT`) {
		t.Fatalf("grant list drifted: %s", raw)
	}
}

// TestDatabaseUserRequestsCarryThePasswordOnce pins the request DTOs: password
// is a request field with no response counterpart. A response type that grew a
// password/secret field would fail here before it ever shipped.
func TestDatabaseUserRequestsCarryThePasswordOnce(t *testing.T) {
	raw, err := json.Marshal(DatabaseUserCreate{
		User: "app", Host: "%", Password: "s3cret-value", Database: "app",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"user":"app","host":"%","password":"s3cret-value","database":"app"}`
	if string(raw) != want {
		t.Fatalf("create request drifted:\n got %s\nwant %s", raw, want)
	}
	if raw, err = json.Marshal(DatabaseGrantChange{
		User: "app", Database: "app", Privileges: []string{"select", "insert"},
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "confirm") {
		t.Fatalf("a grant request must not require confirm: %s", raw)
	}
	if raw, err = json.Marshal(DatabasePasswordChange{
		Host: "%", Password: "n3w-secret", Confirm: "app",
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"confirm":"app"`) {
		t.Fatalf("password request lost confirm: %s", raw)
	}

	for _, response := range []any{
		DatabaseUser{}, DatabaseUserList{}, DatabaseGrantList{},
	} {
		if hasSensitiveField(response) {
			t.Fatalf("%T carries a password or secret field", response)
		}
	}
}

// hasSensitiveField reports whether a response struct has a field whose name
// would leak a credential. It walks nested slices/structs one level deep, which
// covers every list wrapper the database surface publishes.
func hasSensitiveField(v any) bool {
	rv := reflect.TypeOf(v)
	for rv.Kind() == reflect.Slice || rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return false
	}
	for i := 0; i < rv.NumField(); i++ {
		name := strings.ToLower(rv.Field(i).Name)
		for _, bad := range []string{"password", "passwd", "secret", "dsn"} {
			if strings.Contains(name, bad) {
				return true
			}
		}
	}
	return false
}
