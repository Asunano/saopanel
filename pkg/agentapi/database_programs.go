package agentapi

import "time"

// DatabaseProgram is one database program the app store installed on this node,
// joined with the registry row that can manage it (plan 21 P9-2 §3.1.1).
//
// It is not a registry row: the app ledger owns install state, version and the
// unit, while the registry owns the admin connection. A program is the card the
// database page renders, so the two sources meet here and nowhere else.
//
//   - ID is the app id (the app store's key); ServerID is the registry row that
//     manages the same engine, or empty when the program has not been linked.
//   - Engine is the registry's product name (mariadb/postgresql).
//   - Version is the installed app version, State the app ledger state, and
//     Unit the systemd unit (or container name) that runs it.
//   - Ports are the manifest's declared ports. Listen and Socket are copied
//     from the registry row when one exists; they are empty otherwise because
//     the app ledger does not claim a bind address.
//   - DataDir is <root>/data/<app id> when the install created one.
//     DataSizeBytes is a bounded recursive sum of regular files below it; a
//     tree too large to walk in the budget reports the partial size instead of
//     failing the read.
//   - UptimeSeconds is the time since the ledger row last changed state while
//     the program is running. The ledger does not record a process start time,
//     so this value is an approximation and the UI labels it as such.
//   - BackupCount is the number of catalogued dumps of the linked server's
//     schemas; an unlinked program reports 0.
//   - AdminConnection is the credential state of the linked row (ready /
//     required / empty). It is what tells the card whether core management can
//     work right now or the operator must initialize the connection first.
type DatabaseProgram struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Engine        string `json:"engine"`
	Version       string `json:"version"`
	State         string `json:"state"`
	Unit          string `json:"unit"`
	Message       string `json:"message"`
	Ports         []int  `json:"ports"`
	Listen        string `json:"listen"`
	Socket        string `json:"socket"`
	DataDir       string `json:"data_dir"`
	DataSizeBytes int64  `json:"data_size_bytes"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	BackupCount   int    `json:"backup_count"`
	ServerID      string `json:"server_id,omitempty"`
	// AdminConnection says whether the linked registry row already holds a
	// usable admin credential: "ready" when a stored DSN exists, "required"
	// when the row is linked but the credential is missing or its file is gone,
	// and empty when no server row is linked at all. It is a state, never the
	// credential: the DSN itself is never serialised.
	AdminConnection string    `json:"admin_connection,omitempty"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// DatabaseProgramAdminConnection is the request of
// POST /v1/database/programs/{id}/admin-connection, the safe way to give an
// installed program a working admin connection when the install could not
// obtain one from the app package.
//
// Exactly one credential shape is accepted:
//
//   - DSN: a complete engine connection string the operator already uses;
//   - User + Password, plus either Socket (a unix socket path) or Host/Port
//     (TCP, defaulting to loopback and the engine's port).
//
// The agent verifies the connection with a real login before storing anything,
// so a wrong password is 422 and no secret file is written. Password travels in
// once and is never echoed; the response is the program card, which carries
// admin_connection="ready" and no credential.
type DatabaseProgramAdminConnection struct {
	DSN      string `json:"dsn,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	Socket   string `json:"socket,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	// Confirm must repeat the program id from the path: replacing a working
	// admin credential is destructive, so the target is confirmed explicitly.
	Confirm string `json:"confirm"`
}

// DatabaseProgramList is the payload of GET /v1/database/programs. Items is
// always an array (never null), sorted by app id.
type DatabaseProgramList struct {
	Items []DatabaseProgram `json:"items"`
}

// DatabaseRootPasswordChange is the request of
// POST /v1/database/servers/{server_id}/root-password. It is the one route that
// may change a protected account, so it repeats the engine's superuser name in
// Confirm ("root" on MariaDB, "postgres" on PostgreSQL) and spends the
// destructive database.password approval.
//
// Password travels in once and is never echoed. The response reports which
// account was changed and whether the stored admin DSN was rewritten to match
// it; a DSN that authenticated as that account carries the old password and
// would otherwise stop working on the next call.
type DatabaseRootPasswordChange struct {
	Password string `json:"password"`
	Confirm  string `json:"confirm"`
}

// DatabaseRootPasswordResult is the 200 payload of the root reset. Account is
// the engine account that changed; DSNUpdated says the agent rewrote the stored
// admin DSN because it authenticated as that account.
type DatabaseRootPasswordResult struct {
	Account string `json:"account"`
	// Host is the MariaDB account host of the changed root rows
	// ("localhost"); PostgreSQL roles have no host and report "".
	Host       string `json:"host"`
	DSNUpdated bool   `json:"dsn_updated"`
}

// DatabaseProgramAdminResult is the 200 payload of the explicit admin
// connection action. It is the link state and nothing else: the credential was
// verified and stored, and the client reloads the program card for the rest.
type DatabaseProgramAdminResult struct {
	ID              string `json:"id"`
	ServerID        string `json:"server_id"`
	AdminConnection string `json:"admin_connection"`
	Listen          string `json:"listen"`
}
