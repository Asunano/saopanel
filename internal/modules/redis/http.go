package redis

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"saopanel/internal/core/approval"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	raw, err := m.callRedis(r.Context(), protocol.RedisManageRequest{Action: protocol.RedisActionStatus})
	if err != nil {
		writeRedisError(w, err)
		return
	}
	var out protocol.RedisStatus
	if err := json.Unmarshal(raw, &out); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisError, "agent 返回了无法解析的状态"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleKeys(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	q := r.URL.Query()
	match, err := redisctl.NormalizeMatch(q.Get("match"))
	if err != nil {
		writeRedisError(w, err)
		return
	}
	cursor, err := redisctl.NormalizeCursor(q.Get("cursor"))
	if err != nil {
		writeRedisError(w, err)
		return
	}
	raw, err := m.callRedis(r.Context(), protocol.RedisManageRequest{
		Action: protocol.RedisActionScan, Match: match, Cursor: cursor,
	})
	if err != nil {
		writeRedisError(w, err)
		return
	}
	var out protocol.RedisScanResult
	if err := json.Unmarshal(raw, &out); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisError, "agent 返回了无法解析的 keyspace"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) handleKey(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	key, err := redisctl.NormalizeKey(r.URL.Query().Get("key"))
	if err != nil {
		writeRedisError(w, err)
		return
	}
	raw, err := m.callRedis(r.Context(), protocol.RedisManageRequest{
		Action: protocol.RedisActionValue, Key: key,
	})
	if err != nil {
		writeRedisError(w, err)
		return
	}
	var out protocol.RedisValue
	if err := json.Unmarshal(raw, &out); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisError, "agent 返回了无法解析的 key 详情"))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

type deleteKeyRequest struct {
	Key     string `json:"key"`
	Confirm string `json:"confirm"`
}

func (m *Module) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if !redisAdmin(w, r) {
		return
	}
	var body deleteKeyRequest
	if err := decodeJSONBody(w, r, &body); err != nil {
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisRequestInvalid, "删除请求无效："+err.Error()))
		return
	}
	req := protocol.RedisManageRequest{
		Action: protocol.RedisActionDelete, Key: body.Key, Confirm: body.Confirm,
	}
	if err := redisctl.NormalizeManageRequest(&req); err != nil {
		auditRedisDelete(r, body.Key, false, err)
		writeRedisError(w, err)
		return
	}
	raw, err := m.callRedis(r.Context(), req)
	if err != nil {
		auditRedisDelete(r, req.Key, false, err)
		writeRedisError(w, err)
		return
	}
	var out protocol.RedisDeleteResult
	if err := json.Unmarshal(raw, &out); err != nil {
		auditRedisDelete(r, req.Key, false, err)
		writeRedisError(w, redisctl.Coded(protocol.CodeRedisError, "agent 返回了无法解析的删除结果"))
		return
	}
	auditRedisDelete(r, req.Key, out.Deleted, nil)
	writeJSON(w, http.StatusOK, out)
}

func redisAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, protocol.CodeRedisAdminRequired, "administrator role required")
	return false
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func decodeOptionalEmpty(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var body struct{}
	if err := dec.Decode(&body); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeRedisError(w http.ResponseWriter, err error) {
	code := redisctl.CodeOf(err)
	if code == "" {
		code = protocol.CodeRedisError
	}
	writeError(w, redisHTTPStatus(code), code, err.Error())
}

func redisHTTPStatus(code string) int {
	switch code {
	case protocol.CodeRedisAdminRequired:
		return http.StatusForbidden
	case protocol.CodeRedisKeyInvalid, protocol.CodeRedisConfirmInvalid,
		protocol.CodeRedisBackupInvalid, protocol.CodeRedisUnsupported,
		protocol.CodeRedisRequestInvalid:
		return http.StatusUnprocessableEntity
	case protocol.CodeRedisKeyNotFound, protocol.CodeRedisBackupNotFound:
		return http.StatusNotFound
	case protocol.CodeRedisBusy:
		return http.StatusConflict
	case protocol.CodeRedisUnavailable, protocol.CodeRedisCLIMissing, protocol.CodeNodeOffline:
		return http.StatusServiceUnavailable
	case protocol.CodeRedisAuthFailed, protocol.CodeRedisBackupFailed:
		return http.StatusBadGateway
	case protocol.CodeRedisTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}
