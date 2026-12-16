package agentcore

// P2b-4: synchronous file upload. POST /v1/files/upload?path= takes the raw
// bytes as the whole body and writes them through the same pipeline, approval
// and idempotency path as PUT /v1/files/content. The only differences are the
// bound (64 MiB instead of 4 MiB) and the tool id (`files.upload`).
//
// P2 buffers the body in memory. The planned 2 GiB two-phase upload streams
// the bytes instead; until it exists this endpoint is deliberately small and
// says so in its 413 message.

import (
	"bytes"
	"errors"
	"io"
	"net/http"

	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

const (
	// apiPathFilesUpload is the agent upload endpoint. It is POST because the
	// path names the destination and the body is the content, not a resource.
	apiPathFilesUpload = "/v1/files/upload"
	// fileUploadMaxBytes is the P2 synchronous upload bound. It is larger than
	// the 4 MiB small-write bound because an upload is the one operation whose
	// body is expected to be big; 2 GiB streaming belongs to the later phase.
	fileUploadMaxBytes = 64 << 20
)

// apiToolFilesUpload is the approval tool of POST /v1/files/upload. The BFF
// mints the token and the agent compares this exact id, so it lives beside the
// route that names it.
const apiToolFilesUpload = "files.upload"

// requestBodyLimit is the body bound the pre-handler stages enforce. Approval
// hashes the exact bytes and idempotency fingerprints them, so both must read
// an upload body; they cannot keep the small-write bound for this one route.
// Every other write keeps 4 MiB.
func requestBodyLimit(r *http.Request) int64 {
	if r.Method == http.MethodPost && r.URL.Path == apiPathFilesUpload {
		return fileUploadMaxBytes
	}
	return maxFileWriteBytes
}

// handleFileUpload answers POST /v1/files/upload?path=. The body is the file
// content verbatim (no multipart); the precondition decides create vs
// overwrite exactly like PUT /v1/files/content. An empty body creates an empty
// file, which is a valid upload of a zero-byte file.
func (s *APIServer) handleFileUpload(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	real, ok := s.prepareFileWrite(w, r, path, rid)
	if !ok {
		return
	}
	data, ok := readFileUploadBody(w, r, rid)
	if !ok {
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.upload", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{
			Kind: pipeline.OpWrite, Path: real, Reader: bytes.NewReader(data),
		}, real)},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	etag := fileETag(res.SHA256)
	w.Header().Set("ETag", etag)
	// An upload result has the same shape as a content write; reusing the DTO
	// keeps one wire contract (and one etag rule) until an upload-specific
	// result is needed.
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileWriteResult{
			Path: real, SHA256: res.SHA256, Bytes: res.Bytes,
			ETag: etag, SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// readFileUploadBody enforces the 64 MiB bound while reading. Approval and
// idempotency already restored the body, so this is a fresh reader over the
// buffered bytes. ContentLength is checked first only to avoid reading what is
// already known to be too large; a chunked body has -1 and relies on the
// MaxBytesReader.
func readFileUploadBody(w http.ResponseWriter, r *http.Request, rid string) ([]byte, bool) {
	if r.ContentLength > fileUploadMaxBytes {
		writeFileUploadTooLarge(w, rid)
		return nil, false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, fileUploadMaxBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeFileUploadTooLarge(w, rid)
		} else {
			writeAPIError(w, http.StatusInternalServerError, "internal",
				"cannot read request body", rid)
		}
		return nil, false
	}
	return data, true
}

// writeFileUploadTooLarge is the upload's 413. The message names the P2 limit
// so an operator does not read it as the 4 MiB editor-write bound.
func writeFileUploadTooLarge(w http.ResponseWriter, rid string) {
	writePayloadTooLarge(w, rid, "file upload exceeds the 64 MiB limit")
}
