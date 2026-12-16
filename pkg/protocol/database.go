package protocol

// DatabaseRun is the child-process payload for a database dump or restore.
// It never contains a password: SecretFile is a 0600 file the child reads and
// removes. The panel has already resolved the source and validated its paths.
type DatabaseRun struct {
	SourceID  string `json:"source_id"`
	Engine    string `json:"engine"`
	Operation string `json:"operation"` // backup | dump | export | import | restore
	Database  string `json:"database,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      string `json:"port,omitempty"`
	User      string `json:"user,omitempty"`
	// Socket is a Unix socket path (MySQL/MariaDB) or a PostgreSQL socket
	// directory. A non-empty value selects socket mode: the job must not read a
	// password file and must not set a password environment variable.
	Socket string `json:"socket,omitempty"`
	// DumpBin and ImportBin are absolute paths to the packaged dump/import
	// clients. Empty keeps the historical PATH lookup and tool names.
	DumpBin   string `json:"dump_bin,omitempty"`
	ImportBin string `json:"import_bin,omitempty"`
	SQLite    string `json:"sqlite,omitempty"`
	Archive   string `json:"archive"`
	Staging   string `json:"staging,omitempty"`
	// NoOverwrite makes a dump publish fail instead of replacing an existing
	// file. Export uses it so an allowed target path is never clobbered.
	NoOverwrite bool   `json:"no_overwrite,omitempty"`
	Secret      string `json:"secret,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	Keep        int    `json:"keep,omitempty"`
	Estimate    int64  `json:"estimate,omitempty"`
	// PublishUser makes a finished dump readable by the panel account. Root
	// jobs (adopted/TCP servers) otherwise leave a 0600 root-owned artifact the
	// unprivileged panel cannot hash or download.
	PublishUser string `json:"publish_user,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Tool        string `json:"tool,omitempty"`
	// DropOnFailure names a freshly created database that must be removed when
	// a clone import fails. It is never the source database.
	DropOnFailure string `json:"drop_on_failure,omitempty"`
	// AllDatabases makes a dump cover the whole engine instance instead of one
	// schema: mysqldump --all-databases or pg_dumpall. Database is empty in that
	// mode, and import/restore never sets it.
	AllDatabases bool `json:"all_databases,omitempty"`
}
