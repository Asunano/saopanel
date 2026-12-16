package agentapi

import "time"

// The AI attachment surface (P9-6, docs/plan/21 §3.7.5).
//
// The panel keeps the metadata row and the hash; the bytes live on the node the
// attachment was uploaded to. A chat turn therefore carries attachment ids, not
// base64. Init binds the directory, meta.json and the chunked upload session;
// the chunk and complete calls reuse /v1/files/uploads unchanged, so there is
// one transfer protocol and one place whose staging file is trusted.

// AttachmentInitRequest is POST /v1/ai/attachments. It is metadata only: the
// bytes arrive as chunks of the returned upload session. AttachmentID may be
// empty, in which case the agent mints one; the panel normally supplies its own
// so the directory name is known before the first byte moves.
type AttachmentInitRequest struct {
	SessionID    string `json:"session_id"`
	AttachmentID string `json:"attachment_id,omitempty"`
	Filename     string `json:"filename"`
	Mime         string `json:"mime,omitempty"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256,omitempty"`
	// ExpiresAt is the panel's retention deadline in RFC 3339. The agent keeps
	// it in meta.json so a panel restart does not orphan the file; the panel
	// still owns the sweep that deletes it.
	ExpiresAt string `json:"expires_at,omitempty"`
}

// AttachmentInitResult is the 201 answer: where the file will land and the
// upload session that writes it. Path is absolute on the node and is what AI
// file tools receive.
type AttachmentInitResult struct {
	AttachmentID string    `json:"attachment_id"`
	UploadID     string    `json:"upload_id"`
	UploadURL    string    `json:"upload_url"`
	Dir          string    `json:"dir"`
	Path         string    `json:"path"`
	Size         int64     `json:"size"`
	ChunkSize    int64     `json:"chunk_size"`
	Chunks       int       `json:"chunks"`
	MaxBytes     int64     `json:"max_bytes"`
	ExpiresAt    time.Time `json:"expires_at"`
}

// AttachmentMeta is the meta.json the agent writes next to original.bin. It is
// descriptive state, not authority: the panel's row and the file's hash are
// what a restore or a cleanup trust.
type AttachmentMeta struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Filename  string    `json:"filename"`
	Mime      string    `json:"mime,omitempty"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt string    `json:"expires_at,omitempty"`
}

// AttachmentDeleteResult is the answer to DELETE /v1/ai/attachments/{session}/{id}.
type AttachmentDeleteResult struct {
	SessionID    string `json:"session_id"`
	AttachmentID string `json:"attachment_id"`
	Removed      bool   `json:"removed"`
	FreedBytes   int64  `json:"freed_bytes"`
}
