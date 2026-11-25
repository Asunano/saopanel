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
	SQLite    string `json:"sqlite,omitempty"`
	Archive   string `json:"archive"`
	Staging   string `json:"staging,omitempty"`
	Secret    string `json:"secret,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	Keep      int    `json:"keep,omitempty"`
	Estimate  int64  `json:"estimate,omitempty"`
	Actor     string `json:"actor,omitempty"`
	Tool      string `json:"tool,omitempty"`
	// DropOnFailure names a freshly created database that must be removed when
	// a clone import fails. It is never the source database.
	DropOnFailure string `json:"drop_on_failure,omitempty"`
}
