package file

// Streaming endpoints. They exist because invoke is capped at 1MB and parses
// JSON: a 1GB upload must never become a []byte in the panel's heap.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
)

// MaxUpload is the per-file default from 05 §M1-B (2GB).
const MaxUpload = int64(2) << 30

func (m *Module) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /download", m.download)
	mux.HandleFunc("POST /upload", m.upload)
	return mux
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	if m.deps.Policy == nil {
		http.Error(w, "file module is not wired", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	f, err := m.deps.Policy.Open(path, policy.ModeRead)
	if err != nil {
		writeFileError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeFileError(w, &toolError{code: "args_invalid", msg: "not a regular file"})
		return
	}
	// ServeContent streams, supports ranges and sets Content-Length; the file
	// never lands in memory.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	if err := m.ready(); err != nil {
		writeFileError(w, err)
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeFileError(w, &toolError{code: "args_invalid", msg: "path is required"})
		return
	}
	nonce := r.URL.Query().Get("approval")
	args, _ := json.Marshal(map[string]string{"path": path})
	appr, err := m.deps.Approvals.Consume(r.Context(), nonce, "file.upload", approval.HashArgs("file.upload", args))
	if err != nil {
		writeFileError(w, err)
		return
	}

	// The server's ReadTimeout (30s) is right for JSON calls and wrong for a
	// 1GB upload on a home uplink: extend the deadline for this request only.
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Hour)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		writeFileError(w, err)
		return
	}
	// Cap before reading a byte: MaxBytesReader fails the read at the limit, so
	// the pipeline sees an error and rolls back instead of filling the disk.
	body := http.MaxBytesReader(w, r.Body, MaxUpload)
	res, err := m.deps.Pipeline.Run(r.Context(), pipeline.Request{
		Tool: "file.upload", Actor: actorFrom(r.Context()), ApprovalID: appr.ID,
		Ops: []pipeline.Op{{Kind: pipeline.OpWrite, Path: path, Reader: body}},
	})
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": path, "bytes": res.Bytes, "sha256": res.SHA256, "snapshot_id": res.SnapshotID,
	}})
}

func writeFileError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal"
	var denied *policy.DeniedError
	var coded interface{ Code() string }
	switch {
	case errors.As(err, &denied):
		status, code = http.StatusForbidden, denied.Code()
	case errors.As(err, &coded):
		code = coded.Code()
		if code == approval.CodeExpired {
			status = http.StatusConflict
		} else if code == approval.CodeRequired {
			status = http.StatusForbidden
		}
	case errors.Is(err, pipeline.ErrBadOp):
		status, code = http.StatusUnprocessableEntity, "args_invalid"
	case errors.Is(err, pipeline.ErrVerify), errors.Is(err, pipeline.ErrRollback), errors.Is(err, pipeline.ErrNoRollback):
		status, code = http.StatusConflict, "verify_failed"
	default:
		if errors.Is(err, context.Canceled) {
			status, code = http.StatusRequestTimeout, "canceled"
		}
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": map[string]string{"code": code, "msg": err.Error()}})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
