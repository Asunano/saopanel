// Package backup owns the local backup artifact: a deterministic tar.gz, the
// manifest inside it, and the bounded file operations around it.
//
// The panel never writes a site tree: the job child runs as the agent's root
// and does the archive/staging work. This package is the part both sides share.
package backup

import (
	"encoding/json"
	"fmt"
	"time"
)

// FormatVersion is the archive layout version. A reader must refuse a version
// it does not understand instead of guessing.
const FormatVersion = 1

// Manifest is written as the first tar entry and also as a sidecar next to the
// archive, so the panel can index a finished backup without opening it.
//
// SiteJSON is the node's site row (sp_sites in the agent database) at backup
// time. It is deliberately the same
// snapshot shape the trash uses: a restore puts back the row that was backed
// up, not the row that exists today.
type Manifest struct {
	Format        int             `json:"format"`
	SiteID        string          `json:"site_id"`
	SiteName      string          `json:"site_name,omitempty"`
	Domains       []string        `json:"domains,omitempty"`
	Root          string          `json:"root,omitempty"`
	Runtime       string          `json:"runtime,omitempty"`
	Template      string          `json:"template,omitempty"`
	TemplateVer   int             `json:"template_version,omitempty"`
	SiteJSON      json.RawMessage `json:"site"`
	ConfigSHA256  string          `json:"config_sha256"`
	FilesSHA256   string          `json:"files_sha256"`
	FilesCount    int64           `json:"files_count"`
	Bytes         int64           `json:"bytes"`
	CreatedAt     time.Time       `json:"created_at"`
	Node          string          `json:"node,omitempty"`
	Actor         string          `json:"actor,omitempty"`
	Tool          string          `json:"tool,omitempty"`
	DBIncluded    bool            `json:"db_included"`
	Databases     []DatabaseDump  `json:"databases,omitempty"`
	DatabaseBytes int64           `json:"database_bytes,omitempty"`
	SourceVersion int             `json:"source_version,omitempty"`
	// These two are filled only in the sidecar: a file cannot contain its own
	// archive digest. The archive's copy leaves them zero.
	ArchiveSHA256 string `json:"archive_sha256,omitempty"`
	ArchiveBytes  int64  `json:"archive_bytes,omitempty"`
}

// Validate refuses a manifest that cannot be restored safely.
func (m Manifest) Validate() error {
	if m.Format != FormatVersion {
		return fmt.Errorf("backup format %d is not supported (want %d)", m.Format, FormatVersion)
	}
	if m.SiteID == "" {
		return fmt.Errorf("backup manifest has no site id")
	}
	if m.ConfigSHA256 == "" || m.FilesSHA256 == "" {
		return fmt.Errorf("backup manifest is missing a digest")
	}
	if len(m.SiteJSON) == 0 {
		return fmt.Errorf("backup manifest has no site snapshot")
	}
	if m.DBIncluded != (len(m.Databases) > 0) {
		return fmt.Errorf("backup manifest database flag does not match its dump list")
	}
	if m.DatabaseBytes < 0 {
		return fmt.Errorf("backup manifest has a negative database byte count")
	}
	seen := map[string]bool{}
	seenEntry := map[string]bool{}
	var databaseBytes int64
	for _, dump := range m.Databases {
		if err := dump.Validate(); err != nil {
			return err
		}
		databaseBytes += dump.SizeBytes
		key := dump.ServerID + "\x00" + dump.Database
		if seen[key] {
			return fmt.Errorf("backup manifest lists database %s/%s twice", dump.ServerID, dump.Database)
		}
		seen[key] = true
		if seenEntry[dump.Entry] {
			return fmt.Errorf("backup manifest lists archive entry %s twice", dump.Entry)
		}
		seenEntry[dump.Entry] = true
	}
	if databaseBytes != m.DatabaseBytes {
		return fmt.Errorf("backup manifest database bytes do not match its dumps")
	}
	return nil
}

// CreateRequest is one archive to make. Conf is the exact configuration bytes
// captured by the panel before the job started.
type CreateRequest struct {
	BackupID  string
	SiteID    string
	SiteName  string
	Domains   []string
	Runtime   string
	Template  string
	TemplateV int
	SiteJSON  string
	Conf      string
	Root      string
	Archive   string
	Databases []DatabaseSource
	CreatedAt time.Time
	Node      string
	Actor     string
	Tool      string
	Rate      int64
}

// CreateResult is the catalog data the panel records after a successful job.
type CreateResult struct {
	Manifest Manifest
	Size     int64
	SHA256   string
}

// StageRequest extracts an archive into a new directory. The directory is
// created by the caller (the job child) and must not exist yet.
type StageRequest struct {
	Archive        string
	Dir            string
	ExpectedSiteID string
}

// Staged is a fully validated extraction. RootDir is the extracted www tree;
// Conf is the configuration bytes that came with it.
type Staged struct {
	Dir       string
	RootDir   string
	ConfPath  string
	Conf      string
	Manifest  Manifest
	Files     int64
	Bytes     int64
	Databases []StagedDatabase
	ArchiveID string
}
