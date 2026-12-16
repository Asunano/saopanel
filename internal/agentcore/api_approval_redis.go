package agentcore

// Redis approval catalogue and destructive confirm rules (§4.7, §9.16). The
// write routes spend five fixed tool ids; the three destructive ones repeat a
// literal or the target backup name before the token is consumed.

import (
	"encoding/json"
	"net/http"
	"strings"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

const (
	apiToolRedisKeyWrite         = "redis.key.write"
	apiToolRedisKeyDelete        = "redis.key.delete"
	apiToolRedisFlush            = "redis.flush"
	apiToolRedisBackup           = "redis.backup"
	apiToolRedisBackupDelete     = "redis.backup.delete"
	apiToolRedisConnectionWrite  = "redis.connection.write"
	apiToolRedisConnectionDelete = "redis.connection.delete"
)

func init() {
	toolRiskTable[apiToolRedisKeyWrite] = apiApprovalRiskWrite
	toolRiskTable[apiToolRedisKeyDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolRedisFlush] = apiApprovalRiskDestructive
	toolRiskTable[apiToolRedisBackup] = apiApprovalRiskWrite
	toolRiskTable[apiToolRedisBackupDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolRedisConnectionWrite] = apiApprovalRiskWrite
	toolRiskTable[apiToolRedisConnectionDelete] = apiApprovalRiskDestructive
	// redis.key.write serves POST /keys, PUT /keys and POST /keys/expire; the
	// Redis routes check their own methods through runRedisWrite, so this map
	// entry names the primary create method only and is never used for PUT.
	writeToolMethod[apiToolRedisKeyWrite] = http.MethodPost
	writeToolMethod[apiToolRedisKeyDelete] = http.MethodPost
	writeToolMethod[apiToolRedisFlush] = http.MethodPost
	writeToolMethod[apiToolRedisBackup] = http.MethodPost
	writeToolMethod[apiToolRedisBackupDelete] = http.MethodDelete
	writeToolMethod[apiToolRedisConnectionWrite] = http.MethodPost
	writeToolMethod[apiToolRedisConnectionDelete] = http.MethodDelete
}

func requireRedisDeleteKeysConfirm(w http.ResponseWriter, r *http.Request, body []byte, rid string) bool {
	return requireRedisBodyConfirm(w, body, redisctl.RedisConfirmDelete, rid)
}

func requireRedisFlushConfirm(w http.ResponseWriter, r *http.Request, body []byte, rid string) bool {
	return requireRedisBodyConfirm(w, body, redisctl.RedisConfirmFlush, rid)
}

func requireRedisBodyConfirm(w http.ResponseWriter, body []byte, want, rid string) bool {
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil ||
		payload.Confirm == nil || *payload.Confirm != want {
		return redisConfirmInvalid(w, rid, `confirm 必须是 "`+want+`"`)
	}
	return true
}

// requireRedisConnectionDeleteConfirm requires ?confirm= to equal the id from
// DELETE /v1/redis/connections/{id}; the target comes from the route.
func requireRedisConnectionDeleteConfirm(w http.ResponseWriter, r *http.Request, rid string) bool {
	id, ok := redisConnectionIDFromPath(r.URL.Path)
	if !ok {
		return redisConfirmInvalid(w, rid, "缺少可确认的 Redis 连接 id")
	}
	if r.URL.Query().Get("confirm") != id {
		return redisConfirmInvalid(w, rid, "confirm 必须与连接 id 完全一致")
	}
	return true
}

// requireRedisBackupDeleteConfirm requires ?confirm= to equal the backup name
// from the route path; the target never comes from the query itself.
func requireRedisBackupDeleteConfirm(w http.ResponseWriter, r *http.Request, rid string) bool {
	name, ok := redisBackupNameFromPath(r.URL.Path)
	if !ok {
		return redisConfirmInvalid(w, rid, "缺少可确认的 Redis 备份名")
	}
	if r.URL.Query().Get("confirm") != name {
		return redisConfirmInvalid(w, rid, "confirm 必须与备份名完全一致")
	}
	return true
}

func redisConfirmInvalid(w http.ResponseWriter, rid, msg string) bool {
	writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeRedisConfirmInvalid, msg, rid)
	return false
}

// redisBackupNameFromPath extracts the single {name} segment of
// /v1/redis/backups/{name}.
func redisBackupNameFromPath(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, apiPathRedisBackups+"/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	if rest == "." || rest == ".." || strings.ContainsAny(rest, `\?#`) {
		return "", false
	}
	return rest, true
}
