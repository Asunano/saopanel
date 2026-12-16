package agentapi

import "time"

// Write-side file DTOs (P2b-3). Every request and response body is one of
// these; internal/agentcore serves them and the panel BFF decodes them.
//
// A file's etag is its content hash, not a monotonic version:
// `"file:<sha256>"` with the quotes (§7.5). Directories have no etag.

// FilePathPair is the body of POST /v1/files/rename and /v1/files/copy: the
// existing source and the absolute destination. The destination must not exist.
type FilePathPair struct {
	Path string `json:"path"`
	Dest string `json:"dest"`
}

// FileRename is one item of a batch rename: keep the path, change the base
// name. The agent re-joins the parent, so a name cannot smuggle a slash.
type FileRename struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// FileMkdirRequest is the body of POST /v1/files/directories. An empty Mode
// means 0755.
type FileMkdirRequest struct {
	Path string `json:"path"`
	Mode string `json:"mode,omitempty"`
}

// FileChmodRequest is the body of POST /v1/files/chmod. Mode is an octal
// string such as "0644"; chown is deliberately absent from v1.
type FileChmodRequest struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// FileWriteResult is the payload of PUT /v1/files/content. ETag is also sent
// as the response ETag header; it is in the body so a retry can use it without
// a second read.
type FileWriteResult struct {
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	ETag       string `json:"etag"`
	SnapshotID string `json:"snapshot_id"`
}

// FileMkdirResult is the payload of POST /v1/files/directories.
type FileMkdirResult struct {
	Path       string `json:"path"`
	SnapshotID string `json:"snapshot_id"`
}

// FileRenameResult is the payload of POST /v1/files/rename.
type FileRenameResult struct {
	Path       string `json:"path"`
	Dest       string `json:"dest"`
	SnapshotID string `json:"snapshot_id"`
}

// FileCopyResult is the payload of POST /v1/files/copy. The hash and size are
// those of the new copy, verified by the pipeline's read-back.
type FileCopyResult struct {
	Path       string `json:"path"`
	Dest       string `json:"dest"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	SnapshotID string `json:"snapshot_id"`
}

// FileChownRequest is the body of POST /v1/files/chown. User/Group are
// resolved on the node; a numeric id is also accepted by os/user.
type FileChownRequest struct {
	Path  string `json:"path"`
	User  string `json:"user"`
	Group string `json:"group"`
}

// FileChownResult is the payload of POST /v1/files/chown.
type FileChownResult struct {
	Path       string `json:"path"`
	User       string `json:"user"`
	Group      string `json:"group"`
	SnapshotID string `json:"snapshot_id"`
}

// FileChmodResult is the payload of POST /v1/files/chmod. Mode is the
// canonical four-digit octal form of the applied bits.
type FileChmodResult struct {
	Path       string `json:"path"`
	Mode       string `json:"mode"`
	SnapshotID string `json:"snapshot_id"`
}

// FileDeleteResult is the payload of DELETE /v1/files. A delete moves the path
// into the trash; nothing is unlinked.
type FileDeleteResult struct {
	TrashID      string    `json:"trash_id"`
	OriginalPath string    `json:"original_path"`
	ExpiresAt    time.Time `json:"expires_at"`
	SnapshotID   string    `json:"snapshot_id"`
	Bytes        int64     `json:"bytes"`
	SHA256       string    `json:"sha256"`
	Dir          bool      `json:"dir"`
}

// FileTrashEntry mirrors one trash.Store entry on the wire. It is a copy
// rather than the internal type so the contract package stays independent of
// the storage implementation.
type FileTrashEntry struct {
	ID           string    `json:"id"`
	OriginalPath string    `json:"original_path"`
	DeletedAt    time.Time `json:"deleted_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	Size         int64     `json:"size"`
	Dir          bool      `json:"dir"`
	SHA256       string    `json:"sha256"`
	Actor        string    `json:"actor"`
}

// FileTrashList is the payload of GET /v1/files/trash. Entries is always an
// array (never null), newest first.
type FileTrashList struct {
	Entries  []FileTrashEntry `json:"entries"`
	KeepDays int              `json:"keep_days"`
	Root     string           `json:"root"`
}

// FileTrashRestoreRequest is the body of POST /v1/files/trash/restore.
type FileTrashRestoreRequest struct {
	ID string `json:"id"`
}

// FileTrashRestoreResult is the payload of a successful restore.
type FileTrashRestoreResult struct {
	Path       string `json:"path"`
	TrashID    string `json:"trash_id"`
	SnapshotID string `json:"snapshot_id"`
}

// FileTrashPurgeRequest is the body of POST /v1/files/trash/purge. An empty ID
// clears every entry.
type FileTrashPurgeRequest struct {
	ID string `json:"id,omitempty"`
}

// FileTrashPurgeResult is the payload of a purge. Purged is true when the
// purge ran to completion; Removed is the number of entries deleted (one for a
// single id, N for a clear).
type FileTrashPurgeResult struct {
	Purged  bool `json:"purged"`
	Removed int  `json:"removed"`
}

// UploadInitRequest is the body of POST /v1/files/uploads, the first phase of a
// chunked upload. Path is the absolute destination; Size is the exact byte
// count the finished file must have. SHA256 is optional: when present the
// complete call refuses a staging file whose hash differs. Mode is an octal
// string; empty means 0644.
//
// The body is metadata only. The panel approval binds these exact bytes, which
// is why init is the one approval-gated call of the protocol.
type UploadInitRequest struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   string `json:"mode,omitempty"`
}

// UploadInitResult is the payload of a successful init (201 Created). UploadID
// is the session handle for every later chunk, complete and cancel call;
// ChunkSize is fixed for the session and Chunks is the number of indexes
// 0..Chunks-1. ExpiresAt is when the staging file stops being accepted.
type UploadInitResult struct {
	UploadID  string    `json:"upload_id"`
	UploadURL string    `json:"upload_url"`
	Path      string    `json:"path"`
	Size      int64     `json:"size"`
	ChunkSize int64     `json:"chunk_size"`
	Chunks    int       `json:"chunks"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// UploadChunkResult is the payload of one chunk. ReceivedBytes is the committed
// prefix after the call, so a client that retried an already-accepted chunk
// gets the same answer instead of an error. Complete reports whether every byte
// has arrived and the commit call may run.
type UploadChunkResult struct {
	UploadID       string `json:"upload_id"`
	Index          int    `json:"index"`
	ReceivedBytes  int64  `json:"received_bytes"`
	ChunksReceived int    `json:"chunks_received"`
	Chunks         int    `json:"chunks"`
	Complete       bool   `json:"complete"`
}

// UploadCancelResult is the payload of DELETE /v1/files/uploads/{id}. The
// session's staging file is gone; BytesRemoved is what it occupied.
type UploadCancelResult struct {
	UploadID     string `json:"upload_id"`
	Cancelled    bool   `json:"cancelled"`
	BytesRemoved int64  `json:"bytes_removed"`
}
