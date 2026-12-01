package site

// SiteDatabase is one database bound to a site. The panel stores the link; it
// stores no database password here. The join fields tell the page which engine
// and listener the database is on without exposing the server's admin secret.

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var (
	// ErrDatabaseServerNotFound means the database server has no catalog row.
	ErrDatabaseServerNotFound = errors.New("database server not found")
	// ErrDatabaseNotFound means the catalog has no database under that server.
	ErrDatabaseNotFound = errors.New("database not found")
	// ErrSiteDatabaseNotFound means the database is not bound to this site.
	ErrSiteDatabaseNotFound = errors.New("database is not bound to this site")
)

// SiteDatabase is the read model for one binding.
type SiteDatabase struct {
	SiteID         string    `json:"site_id"`
	ServerID       string    `json:"server_id"`
	DatabaseID     string    `json:"database_id"`
	DatabaseName   string    `json:"database_name"`
	Charset        string    `json:"charset,omitempty"`
	Engine         string    `json:"engine"`
	ServerListen   string    `json:"server_listen"`
	ManagementMode string    `json:"management_mode"`
	Purpose        string    `json:"purpose,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// SiteDatabaseSnapshot is the smallest record a trash restore needs: where
// the database lived and what the binding was for. Engine/listener fields are
// derived from the catalog and deliberately not frozen into the snapshot.
type SiteDatabaseSnapshot struct {
	ServerID     string `json:"server_id"`
	DatabaseID   string `json:"database_id"`
	DatabaseName string `json:"database_name,omitempty"`
	Purpose      string `json:"purpose,omitempty"`
}

// SnapshotSiteDatabases encodes the bindings that a site deletion must carry
// into the recycle bin.
func SnapshotSiteDatabases(rows []SiteDatabase) string {
	out := make([]SiteDatabaseSnapshot, 0, len(rows))
	for _, row := range rows {
		out = append(out, SiteDatabaseSnapshot{
			ServerID: row.ServerID, DatabaseID: row.DatabaseID,
			DatabaseName: row.DatabaseName, Purpose: row.Purpose,
		})
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// ParseSiteDatabaseSnapshots reads a trash binding snapshot. An empty value
// means the entry predates binding snapshots, which is treated as no bindings.
func ParseSiteDatabaseSnapshots(raw string) ([]SiteDatabaseSnapshot, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []SiteDatabaseSnapshot
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}
