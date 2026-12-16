package agentapi

import "time"

// P12-3: the metadata half of a project-bundle upload. The archive itself
// travels as ordered chunks; this body only declares what the agent will
// enforce at complete.
type DockerBackupImportInitRequest struct {
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	// SHA256 is optional: when present the agent verifies the staged bytes
	// against it, and a mismatch discards the session.
	SHA256 string `json:"sha256,omitempty"`
}

// DockerBackupImportInitResult is the 201 answer of the import init. The
// archive path is deliberately absent: the import id names the one staging
// file the agent created.
type DockerBackupImportInitResult struct {
	ImportID  string    `json:"import_id"`
	UploadURL string    `json:"upload_url"`
	Filename  string    `json:"filename"`
	Size      int64     `json:"size"`
	ChunkSize int64     `json:"chunk_size"`
	Chunks    int       `json:"chunks"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}
