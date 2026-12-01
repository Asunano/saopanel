package redis

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func (m *Module) handleBackups(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	backups, err := redisctl.ListBackups(redisctl.BackupDir(m.dataDir()))
	if err != nil {
		writeRedisError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.RedisBackupList{
		Backups: backups, Count: len(backups),
	})
}

func (m *Module) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	if err := decodeOptionalEmpty(w, r); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisRequestInvalid,
			"创建备份请求无效："+err.Error()))
		return
	}
	raw, err := m.callRedis(r.Context(), protocol.RedisManageRequest{
		Action: protocol.RedisActionBackup,
	})
	if err != nil {
		writeRedisError(w, err)
		return
	}
	var backup protocol.RedisBackup
	if err := json.Unmarshal(raw, &backup); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisError,
			"agent 返回了无法解析的备份结果"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backup": backup})
}

func (m *Module) handleDownload(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	name := r.PathValue("name")
	file, info, err := redisctl.OpenBackup(redisctl.BackupDir(m.dataDir()), name)
	if err != nil {
		writeRedisError(w, err)
		return
	}
	defer file.Close()
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": name})
	if disposition == "" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", disposition)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

// auditRedisDelete records only the first 12 hex characters of sha256(key) and
// its byte length. Neither the key nor an agent error message is copied into
// the event.
func auditRedisDelete(r *http.Request, key string, deleted bool, err error) {
	sum := sha256.Sum256([]byte(key))
	extra := map[string]any{
		"key_sha256": hex.EncodeToString(sum[:6]),
		"key_length": len(key),
		"deleted":    deleted,
	}
	if code := redisctl.CodeOf(err); code != "" {
		extra["error"] = code
	}
	audit.Emit(r.Context(), audit.Event{
		Actor: approval.ActorFrom(r.Context()), Event: "redis.key_delete",
		Module: Name, Tool: protocol.RedisTool, Extra: extra,
	})
}
