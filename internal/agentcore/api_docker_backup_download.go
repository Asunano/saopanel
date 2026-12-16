package agentcore

// One download path for project and container bundles: resolve an
// agent-owned file, refuse a non-regular file, and stream it with Range/HEAD
// support. Neither handler accepts a filesystem path from the caller.

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// extendDownloadDeadline gives one download response the route's whole budget.
// The server's write deadline bounds the entire response, not one write, so a
// body that takes longer than 30s to stream is cut mid-file. It is set before
// ServeContent, so the full body and a Range slice are covered alike.
func extendDownloadDeadline(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(
		time.Now().Add(dockerBackupDownloadTimeout + writeDeadlineMargin))
}

func (s *APIServer) serveDockerBackupArchive(w http.ResponseWriter, r *http.Request,
	rid, name string, resolve func() (string, error)) {
	path, err := resolve()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeAPIError(w, http.StatusNotFound, protocol.CodeDockerBackupNotFound,
				"备份文件不存在或已过期", rid)
			return
		}
		writeDockerError(w, rid, err)
		return
	}
	info, err := os.Lstat(path)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, protocol.CodeDockerBackupNotFound,
			"备份文件不存在或已过期", rid)
		return
	}
	if !info.Mode().IsRegular() {
		writeAPIError(w, http.StatusConflict, protocol.CodeDockerBackupInvalid,
			"备份文件不是普通文件", rid)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		writeDockerError(w, rid, dockerctl.Coded(protocol.CodeDockerError, "备份文件不可读"))
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", dockerBackupContentTypeFor(name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": name}))
	extendDownloadDeadline(w)
	http.ServeContent(w, r, name, info.ModTime(), file)
}
