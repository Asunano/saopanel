package agentcore

// Redis RDB backup routes: list/create (POST /v1/redis/backups), delete
// (DELETE /v1/redis/backups/{name}?confirm=name) and the binary download
// (GET/HEAD /v1/redis/backups/{name}/download). Creation is the one long
// request (15 minutes) and extends the server write deadline; the list and
// download keep the ordinary budgets.

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

const (
	// redisBackupTimeout bounds one synchronous RDB export.
	redisBackupTimeout = 15 * time.Minute
	// redisBackupContentType is the raw RDB filename MIME.
	redisBackupContentType = "application/octet-stream"
)

func (s *APIServer) routeRedisBackupsCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleRedisBackupsList(w, r, rid)
	case http.MethodPost:
		s.runRedisWrite(w, r, apiToolRedisBackup, http.MethodPost, rid, s.handleRedisBackupCreate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

func (s *APIServer) routeRedisBackupChild(w http.ResponseWriter, r *http.Request, rid string) {
	rest, _ := strings.CutPrefix(r.URL.Path, apiPathRedisBackups+"/")
	segs := strings.Split(rest, "/")
	switch {
	case len(segs) == 1 && segs[0] != "":
		s.routeRedisBackupItem(w, r, rid, segs[0])
	case len(segs) == 2 && segs[0] != "" && segs[1] == "download":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeMethodNotAllowed(w, rid, "GET, HEAD")
			return
		}
		s.handleRedisBackupDownload(w, r, rid, segs[0])
	default:
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	}
}

func (s *APIServer) routeRedisBackupItem(w http.ResponseWriter, r *http.Request, rid, name string) {
	if r.Method != http.MethodDelete {
		writeMethodNotAllowed(w, rid, http.MethodDelete)
		return
	}
	s.runRedisWrite(w, r, apiToolRedisBackupDelete, http.MethodDelete, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleRedisBackupDelete(w, r, rid, name)
		})
}

func (s *APIServer) handleRedisBackupsList(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := mgr.ListBackups(ctx, redisQueryConn(r))
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisBackupCreate(w http.ResponseWriter, r *http.Request, rid string) {
	if !validateRedisEmptyObject(w, r, rid) {
		return
	}
	extendWriteDeadline(w, redisBackupTimeout+writeDeadlineMargin)
	ctx, cancel := context.WithTimeout(r.Context(), redisBackupTimeout)
	defer cancel()
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	backup, err := mgr.Backup(ctx, redisQueryConn(r))
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, protocol.RedisBackupCreateResult{Backup: backup}, rid)
}

// validateRedisEmptyObject accepts an absent body or {} for the backup create
// and rejects unknown fields or trailing values.
func validateRedisEmptyObject(w http.ResponseWriter, r *http.Request, rid string) bool {
	body, ok := readRedisJSONBody(w, r, rid, true)
	if !ok {
		return false
	}
	if len(body) == 0 {
		return true
	}
	if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
		redisRequestInvalid(w, rid, `请求体必须是空或 {}`)
		return false
	}
	var payload map[string]json.RawMessage
	if err := decodeStrict(body, &payload); err != nil || len(payload) != 0 {
		redisRequestInvalid(w, rid, `请求体必须是空或 {}`)
		return false
	}
	return true
}

func (s *APIServer) handleRedisBackupDelete(w http.ResponseWriter, r *http.Request, rid, name string) {
	confirm := r.URL.Query().Get("confirm")
	if err := redisctl.NormalizeBackupDelete(name, confirm); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	result, err := mgr.DeleteBackup(ctx, redisQueryConn(r), name, confirm)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisBackupDownload(w http.ResponseWriter, r *http.Request, rid, name string) {
	if err := redisctl.ValidateBackupName(name); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	file, info, err := mgr.OpenBackup(ctx, redisQueryConn(r), name)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	if file == nil || info == nil {
		writeAPIError(w, http.StatusBadGateway, protocol.CodeRedisBackupFailed,
			"Redis 备份文件不可用", rid)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", redisBackupContentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, info.ModTime(), file)
}
