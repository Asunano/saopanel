package backup

// Database dumps carried by a site archive. The manifest entry is the
// authority: it names the source server and database, the tar entry that holds
// the dump, and the digest the reader must verify before a restore.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// DatabaseDump is one logical dump inside a site archive.
type DatabaseDump struct {
	ServerID  string    `json:"server_id"`
	Database  string    `json:"database"`
	Engine    string    `json:"engine"`
	Tool      string    `json:"tool,omitempty"`
	Charset   string    `json:"charset,omitempty"`
	Entry     string    `json:"entry"`
	SizeBytes int64     `json:"size_bytes"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
}

// DatabaseSource is a dump file on disk plus the catalog facts the archive
// writer needs. SourcePath and BackupName stay panel-side; they are not written
// into the archive manifest.
type DatabaseSource struct {
	ServerID   string
	Database   string
	Engine     string
	Tool       string
	Charset    string
	BackupName string
	SourcePath string
	SizeBytes  int64
	SHA256     string
	CreatedAt  time.Time
}

// StagedDatabase is one dump extracted from an archive.
type StagedDatabase struct {
	DatabaseDump
	Path string `json:"-"`
}

// DatabaseRestoreResult is the observable outcome of restoring one dump. A
// failed import keeps the staged database backup artifact so the operator can
// inspect or retry it; the site response carries this row instead of folding
// the failure into one opaque error.
type DatabaseRestoreResult struct {
	ServerID   string `json:"server_id"`
	Database   string `json:"database"`
	OK         bool   `json:"ok"`
	State      string `json:"state"`
	JobID      string `json:"job_id,omitempty"`
	Message    string `json:"message,omitempty"`
	BackupName string `json:"backup_name,omitempty"`
}

// Validate refuses a dump the archive reader could not restore safely.
func (d DatabaseDump) Validate() error {
	if strings.TrimSpace(d.ServerID) == "" {
		return fmt.Errorf("database dump has no server id")
	}
	if strings.TrimSpace(d.Database) == "" {
		return fmt.Errorf("database dump has no database name")
	}
	if strings.TrimSpace(d.Engine) == "" {
		return fmt.Errorf("database dump has no engine")
	}
	if !validDatabaseEntry(d.Entry) {
		return fmt.Errorf("database dump entry %q is not a safe archive path", d.Entry)
	}
	if d.SizeBytes <= 0 {
		return fmt.Errorf("database dump %s/%s has no content", d.ServerID, d.Database)
	}
	if !validDigest(d.SHA256) {
		return fmt.Errorf("database dump %s/%s has an invalid digest", d.ServerID, d.Database)
	}
	return nil
}

// StagingDatabasePath resolves the manifest entry under a staging directory.
// The entry was validated before extraction; the containment check is the
// second line of defence for a sidecar or archive edited by hand.
func StagingDatabasePath(dir, entry string) (string, error) {
	if !validDatabaseEntry(entry) {
		return "", fmt.Errorf("database archive entry %q is not safe", entry)
	}
	target := filepath.Join(dir, filepath.FromSlash(entry))
	rel, err := filepath.Rel(dir, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("database archive entry %q escapes staging", entry)
	}
	return target, nil
}

func validDatabaseEntry(entry string) bool {
	if entry == "" || strings.HasPrefix(entry, "/") || strings.Contains(entry, "..") {
		return false
	}
	clean := path.Clean(entry)
	if clean != entry || path.Dir(clean) != "databases" {
		return false
	}
	base := path.Base(clean)
	return base != "" && base != "." && base != ".." && !strings.Contains(base, `\`)
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// databaseManifest turns the panel's dump descriptors into the archive's
// manifest entries and assigns stable, non-user-controlled tar names.
func databaseManifest(sources []DatabaseSource, now time.Time) ([]DatabaseDump, int64, error) {
	out := make([]DatabaseDump, 0, len(sources))
	seen := map[string]bool{}
	var total int64
	for i, source := range sources {
		if err := absolute("database source", source.SourcePath); err != nil {
			return nil, 0, err
		}
		if source.SizeBytes <= 0 {
			return nil, 0, fmt.Errorf("database source %s/%s is empty", source.ServerID, source.Database)
		}
		key := source.ServerID + "\x00" + source.Database
		if seen[key] {
			return nil, 0, fmt.Errorf("database %s/%s appears twice", source.ServerID, source.Database)
		}
		seen[key] = true
		created := source.CreatedAt
		if created.IsZero() {
			created = now
		}
		dump := DatabaseDump{
			ServerID: source.ServerID, Database: source.Database, Engine: source.Engine,
			Tool: source.Tool, Charset: source.Charset,
			Entry:     fmt.Sprintf("databases/%04d.sql", i+1),
			SizeBytes: source.SizeBytes, SHA256: source.SHA256, CreatedAt: created,
		}
		if err := dump.Validate(); err != nil {
			return nil, 0, err
		}
		total += source.SizeBytes
		out = append(out, dump)
	}
	return out, total, nil
}
