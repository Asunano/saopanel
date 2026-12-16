package agentapi

import "time"

// DomainDatabase is the database-registry domain in Capabilities.Domains. It
// lives with the database DTOs because the domain lands together with its
// endpoints, the same way DomainCron and DomainAppstore do.
const DomainDatabase = "database"

// DatabaseServer is one sp_database_servers row as the read-only node API
// serves it: the payload of GET /v1/database/servers/{id} and one item of
// GET /v1/database/servers.
//
// The two version fields keep the registry's column names:
//   - Version is the engine version (sp_database_servers.version), e.g.
//     "16.2". It is not a counter and never moves because a row was edited.
//   - ResourceVersion is the concurrency version and the number in the ETag
//     `"db:<id>:<resource_version>"`. It is also the parent If-Match value of
//     every child write (agent-api §7.6, §7.7), which is why it travels in the
//     body as well as in the header.
//
// HasSecret reports whether an admin secret file is registered for this
// server. The file reference itself (secret_ref) is agent-local and is
// deliberately absent from the wire: a client learns that a credential exists,
// never where it lives.
//
// DSN is the one write-only field: a create or update may carry the admin DSN
// once, the agent stores it under state/secrets/databases and answers with
// has_secret instead. A response never sets it, and no response type or error
// carries it back.
type DatabaseServer struct {
	ID              string    `json:"id"`
	Engine          string    `json:"engine"`
	Name            string    `json:"name"`
	Listen          string    `json:"listen"`
	ManagementMode  string    `json:"management_mode"`
	Version         string    `json:"version"`
	ResourceVersion int       `json:"resource_version"`
	HasSecret       bool      `json:"has_secret"`
	DSN             string    `json:"dsn,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Database is one sp_databases row: a schema on a registered server. It is the
// payload of GET /v1/database/databases/{id} and one item of
// GET /v1/database/servers/{server_id}/databases.
//
// ResourceVersion is the number in ETag `"dbserver:<id>:<resource_version>"`.
// Per agent-api §7.7 that validator is for display and conditional GET only:
// schema writes are guarded by the parent server's If-Match, not by this one.
type Database struct {
	ID              string `json:"id"`
	ServerID        string `json:"server_id"`
	Name            string `json:"name"`
	Charset         string `json:"charset"`
	Purpose         string `json:"purpose"`
	ResourceVersion int    `json:"resource_version"`
	ETag            string `json:"etag"`
}

// DatabaseBackup is one sp_database_backups row: the catalogue entry of a dump
// taken from one schema. It is the payload of
// GET /v1/database/backups/{id} and one item of
// GET /v1/database/databases/{database_id}/backups.
//
// Path is the agent-local archive path, never a URL or a downloadable location;
// the bytes are not in the node database. There is no resource_version and no
// ETag: a dump is content plus a lifecycle state, and backup actions use the
// parent server's If-Match (agent-api §7.7). State is the stored lifecycle
// name (queued, running, ready, failed, canceled, missing) and stays a string,
// so a client renders a state a newer agent added instead of failing to decode
// the response.
type DatabaseBackup struct {
	ID string `json:"id"`
	// ServerID is the instance the archive belongs to; DatabaseID is its schema
	// (empty on a full-instance dump).
	ServerID   string `json:"server_id,omitempty"`
	DatabaseID string `json:"database_id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256"`
	State      string `json:"state"`
	// Scope is "database" or "instance". An older client that does not know the
	// field still sees DatabaseID empty on an instance dump.
	Scope     string    `json:"scope,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// DatabaseServerList is the payload of GET /v1/database/servers. Items is
// always an array (never null). The registry is a small set read whole, so
// there is no cursor and no has_more.
type DatabaseServerList struct {
	Items []DatabaseServer `json:"items"`
}

// DatabaseList is the payload of
// GET /v1/database/servers/{server_id}/databases. Items is always an array,
// never null.
type DatabaseList struct {
	Items []Database `json:"items"`
}

// DatabaseBackupList is the payload of
// GET /v1/database/databases/{database_id}/backups. Items is always an array,
// never null.
type DatabaseBackupList struct {
	Items []DatabaseBackup `json:"items"`
}

// DatabaseUser is one account that exists inside a registered engine, not a
// row in the agent database: users are engine objects, so the registry holds no
// table for them (agent-data-ownership §8, plan 16 P4d-4).
//
// Host is the account's host part on MariaDB/MySQL ("%" is every host) and is
// empty on PostgreSQL, whose roles have no host. Role is an engine-level hint,
// never a permission the agent grants: PostgreSQL reports superuser/login/role
// from pg_roles, MariaDB leaves it empty. Protected accounts are listed like
// any other account; the write routes refuse to change them.
type DatabaseUser struct {
	User string `json:"user"`
	Host string `json:"host,omitempty"`
	Role string `json:"role,omitempty"`
}

// DatabaseUserList is the payload of
// GET /v1/database/servers/{server_id}/users. Items is always an array.
type DatabaseUserList struct {
	Items []DatabaseUser `json:"items"`
}

// DatabaseGrantList is the payload of
// GET /v1/database/servers/{server_id}/users/{user}/grants. Items is the
// engine's own grant text: MariaDB returns the SHOW GRANTS statements,
// PostgreSQL returns the role attributes and memberships the agent can read.
// The list is display-only; it is not parsed back into a permission model.
type DatabaseGrantList struct {
	Items []string `json:"items"`
}

// DatabaseUserCreate is the request of POST
// /v1/database/servers/{server_id}/users. Password appears here once and is
// never echoed, logged or stored by the agent. A non-empty Database grants the
// closed DML set (SELECT, INSERT, UPDATE, DELETE) on that schema to the new
// account; an empty one creates a login without schema privileges.
type DatabaseUserCreate struct {
	User     string `json:"user"`
	Host     string `json:"host,omitempty"`
	Password string `json:"password"`
	Database string `json:"database,omitempty"`
}

// DatabaseGrantChange is the request of both grant routes: POST applies the
// listed privileges, DELETE removes them. Host is the MariaDB account host
// (empty means "%"); Database is required on both engines. Confirm is read only
// by a revoke, where §4.7 makes the caller repeat "user@database".
type DatabaseGrantChange struct {
	User     string `json:"user"`
	Host     string `json:"host,omitempty"`
	Database string `json:"database"`
	// Table narrows the grant to one table of Database. Empty means the whole
	// database. It is a grant string, never a row-level editor.
	Table      string   `json:"table,omitempty"`
	Privileges []string `json:"privileges"`
	Confirm    string   `json:"confirm,omitempty"`
}

// DatabasePasswordChange is the request of
// PUT /v1/database/servers/{server_id}/users/{user}/password. Confirm repeats
// the user name from the path (§4.7, destructive). Neither the old nor the new
// password is returned; the agent writes neither to a log nor to the registry.
type DatabasePasswordChange struct {
	Host     string `json:"host,omitempty"`
	Password string `json:"password"`
	Confirm  string `json:"confirm"`
}

// DatabaseColumn is one column in the read-only introspection view.
type DatabaseColumn struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Nullable bool    `json:"nullable"`
	Default  *string `json:"default,omitempty"`
	Key      string  `json:"key,omitempty"`
	Extra    string  `json:"extra,omitempty"`
}

// DatabaseTable is one table/view and its columns.
type DatabaseTable struct {
	Name    string           `json:"name"`
	Type    string           `json:"type"`
	Columns []DatabaseColumn `json:"columns"`
}

// DatabaseSchema is the read-only introspection payload. Arbitrary SQL is not
// part of v1: the agent exposes catalogue metadata, never a query proxy.
type DatabaseSchema struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Engine string          `json:"engine"`
	Tables []DatabaseTable `json:"tables"`
}
