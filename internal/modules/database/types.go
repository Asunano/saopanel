package database

import "time"

// Source is one registered database. It never carries secret material.
type Source struct {
	ID                string    `json:"id"`
	Engine            string    `json:"engine"`
	DisplayName       string    `json:"display_name"`
	Database          string    `json:"database,omitempty"`
	SQLitePath        string    `json:"sqlite_path,omitempty"`
	DSNRedacted       string    `json:"dsn_redacted,omitempty"`
	QueryEnabled      bool      `json:"query_enabled"`
	ReadOnly          bool      `json:"read_only"`
	HasSecret         bool      `json:"has_secret"`
	ManagementEnabled bool      `json:"management_enabled"`
	HasAdminSecret    bool      `json:"has_admin_secret"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
	LastOKAt          time.Time `json:"last_ok_at,omitempty"`
	LastErrorCode     string    `json:"last_error_code,omitempty"`
	ManagedAt         time.Time `json:"managed_at,omitempty"`
}

// RegisterInput is the one-time registration payload. SQLite uses SQLitePath;
// MySQL/Postgres use DSN and store it in a 0600 secret file.
type RegisterInput struct {
	ID          string `json:"id"`
	Engine      string `json:"engine"`
	DisplayName string `json:"display_name"`
	SQLitePath  string `json:"sqlite_path"`
	DSN         string `json:"dsn,omitempty"`
}

// ListResult is the page payload.
type ListResult struct {
	Sources       []Source `json:"sources"`
	Count         int      `json:"count"`
	SQLiteEnabled bool     `json:"sqlite_enabled"`
	AllowDirs     []string `json:"allow_dirs,omitempty"`
}

// Column is one SQLite column.
type Column struct {
	Name    string `json:"name"`
	Type    string `json:"type,omitempty"`
	NotNull bool   `json:"not_null,omitempty"`
	PK      bool   `json:"pk,omitempty"`
}

// Index is one SQLite index.
type Index struct {
	Name    string   `json:"name"`
	Unique  bool     `json:"unique"`
	Columns []string `json:"columns"`
}

// Table is one table or view in the schema.
type Table struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Columns      []Column `json:"columns"`
	Indexes      []Index  `json:"indexes,omitempty"`
	RowsEstimate int64    `json:"rows_estimate"`
}

// SchemaResult is the schema tree for one source.
type SchemaResult struct {
	Source    Source  `json:"source"`
	Tables    []Table `json:"tables"`
	Truncated bool    `json:"truncated"`
}

// Result is one preview/query result. Rows are already redacted and bounded.
type Result struct {
	Columns         []string         `json:"columns"`
	Rows            []map[string]any `json:"rows"`
	ReturnedRows    int              `json:"returned_rows"`
	ReturnedBytes   int              `json:"returned_bytes"`
	Truncated       bool             `json:"truncated"`
	RedactedColumns []string         `json:"redacted_columns,omitempty"`
	DurationMS      int64            `json:"duration_ms"`
}

// PreviewInput is the bounded preview request.
type PreviewInput struct {
	Table string `json:"table"`
	Limit int    `json:"limit"`
}

// ManagementInfo is the safe status payload for the management gate. It never
// includes the admin DSN or its file path.
type ManagementInfo struct {
	Source                  Source `json:"source"`
	AdminCredentialRequired bool   `json:"admin_credential_required"`
	Supported               bool   `json:"supported"`
}

// BackupEntry is one file in the independent database backup directory.
type BackupEntry struct {
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	Size           int64      `json:"size"`
	CreatedAt      time.Time  `json:"created_at"`
	RemoteProvider string     `json:"remote_provider,omitempty"`
	UploadedAt     *time.Time `json:"uploaded_at,omitempty"`
	RemoteError    string     `json:"remote_error,omitempty"`
	RemoteKey      string     `json:"-"`
}

// BackupList is the backup tab payload.
type BackupList struct {
	Source  Source        `json:"source"`
	Backups []BackupEntry `json:"backups"`
}
