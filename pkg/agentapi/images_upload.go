package agentapi

import "time"

// ImageUploadInitRequest is the body of POST /v1/images/uploads, the metadata
// half of the agent-side image transfer. Kind selects what the archive is for:
// "build" is an extracted .tar.gz build context, "load" is a `docker save`
// archive. The bytes never travel in this request.
type ImageUploadInitRequest struct {
	Kind     string `json:"kind"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
}

// ImageUploadInitResult is the payload of a successful init (201 Created).
// UploadID is the handle every chunk, complete and cancel call needs. Kind and
// Filename echo the session so a page that lost the init answer can confirm
// what it is uploading. The final inbox path is deliberately absent: it is
// minted and verified at complete.
type ImageUploadInitResult struct {
	UploadID  string    `json:"upload_id"`
	UploadURL string    `json:"upload_url"`
	Kind      string    `json:"kind"`
	Filename  string    `json:"filename"`
	Size      int64     `json:"size"`
	ChunkSize int64     `json:"chunk_size"`
	Chunks    int       `json:"chunks"`
	MaxBytes  int64     `json:"max_bytes"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ImageUploadResult is the payload of a successful complete. Path is the
// absolute inbox file the build/load call must name; Kind repeats the session
// kind so the caller cannot mix a build context with a load archive by
// accident.
type ImageUploadResult struct {
	UploadID string `json:"upload_id"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256"`
}
