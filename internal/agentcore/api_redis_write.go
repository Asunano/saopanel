package agentcore

// Redis key mutations over the v1 API. Each route validates its query/body
// before the backend runs, spends an approval token through runRedisWrite and
// delegates to redisctl; the handler validates the decoded shape again so a
// direct HTTP call cannot rely on the approval confirm check alone.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

// routeRedisKeysCollection splits GET/POST/PUT on /v1/redis/keys.
func (s *APIServer) routeRedisKeysCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleRedisKeys(w, r, rid)
	case http.MethodPost:
		s.runRedisWrite(w, r, apiToolRedisKeyWrite, http.MethodPost, rid, s.handleRedisKeyCreate)
	case http.MethodPut:
		s.runRedisWrite(w, r, apiToolRedisKeyWrite, http.MethodPut, rid, s.handleRedisKeyUpdate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST, PUT")
	}
}

// routeRedisKeyAction owns the two action words under /keys that collide with
// the single-segment key read: GET/HEAD reads a key literally named "delete"
// or "expire", POST is the action, and other methods are 405.
func (s *APIServer) routeRedisKeyAction(w http.ResponseWriter, r *http.Request, rid, action string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleRedisValue(w, r, rid, action)
	case http.MethodPost:
		if action == "delete" {
			s.runRedisWrite(w, r, apiToolRedisKeyDelete, http.MethodPost, rid, s.handleRedisKeysDelete)
			return
		}
		s.runRedisWrite(w, r, apiToolRedisKeyWrite, http.MethodPost, rid, s.handleRedisKeysExpire)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

func (s *APIServer) routeRedisFlush(w http.ResponseWriter, r *http.Request, rid string) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, rid, http.MethodPost)
		return
	}
	s.runRedisWrite(w, r, apiToolRedisFlush, http.MethodPost, rid, s.handleRedisFlush)
}

// runRedisWrite is the Redis write pipeline: method, backend readiness,
// idempotency, approval, handler. It is runCronWrite with a backend gate so a
// node without a Redis manager answers 503 before a token is spent.
func (s *APIServer) runRedisWrite(w http.ResponseWriter, r *http.Request,
	tool, method, rid string, handler apiWriteHandler) {
	if !requireWriteMethod(w, r, method, rid) {
		return
	}
	if _, ok := s.redisBackend(w, rid); !ok {
		return
	}
	pending, ok := s.beginIdempotent(w, r, rid)
	if !ok {
		return
	}
	if !s.requireApproval(w, r, tool, rid) {
		s.abortIdempotent(context.Background(), pending)
		return
	}
	if pending == nil {
		handler(w, r, rid)
		return
	}
	cap := newIdemCapture(w)
	handler(cap, r, rid)
	s.finishIdempotent(w, cap, pending, rid)
}

func (s *APIServer) handleRedisKeyCreate(w http.ResponseWriter, r *http.Request, rid string) {
	db, conn, req, ok := decodeRedisKeyWrite(w, r, rid)
	if !ok {
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.Create(ctx, db, conn, req)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisKeyUpdate(w http.ResponseWriter, r *http.Request, rid string) {
	db, conn, req, ok := decodeRedisKeyWrite(w, r, rid)
	if !ok {
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.Update(ctx, db, conn, req)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func decodeRedisKeyWrite(w http.ResponseWriter, r *http.Request, rid string) (
	int, string, protocol.RedisKeyWriteRequest, bool) {
	var req protocol.RedisKeyWriteRequest
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return 0, "", req, false
	}
	body, ok := readRedisJSONBody(w, r, rid, false)
	if !ok {
		return 0, "", req, false
	}
	if err := decodeStrict(body, &req); err != nil {
		redisRequestInvalid(w, rid, "请求体不是有效的 Redis key JSON")
		return 0, "", req, false
	}
	if err := redisctl.NormalizeKeyWrite(&req); err != nil {
		writeRedisError(w, rid, err)
		return 0, "", req, false
	}
	return db, redisQueryConn(r), req, true
}

func (s *APIServer) handleRedisKeysDelete(w http.ResponseWriter, r *http.Request, rid string) {
	var req protocol.RedisDeleteKeysRequest
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return
	}
	body, ok := readRedisJSONBody(w, r, rid, false)
	if !ok {
		return
	}
	if err := decodeStrict(body, &req); err != nil {
		redisRequestInvalid(w, rid, "请求体不是有效的批量删除 JSON")
		return
	}
	if err := redisctl.NormalizeDeleteKeys(&req); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.DeleteKeys(ctx, db, redisQueryConn(r), req)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisKeysExpire(w http.ResponseWriter, r *http.Request, rid string) {
	var req protocol.RedisExpireRequest
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return
	}
	body, ok := readRedisJSONBody(w, r, rid, false)
	if !ok {
		return
	}
	if err := decodeStrict(body, &req); err != nil {
		redisRequestInvalid(w, rid, "请求体不是有效的批量过期 JSON")
		return
	}
	if err := redisctl.NormalizeExpire(&req); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.Expire(ctx, db, redisQueryConn(r), req)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisFlush(w http.ResponseWriter, r *http.Request, rid string) {
	var req protocol.RedisFlushRequest
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return
	}
	body, ok := readRedisJSONBody(w, r, rid, false)
	if !ok {
		return
	}
	if err := decodeStrict(body, &req); err != nil {
		redisRequestInvalid(w, rid, "请求体不是有效的清空数据库 JSON")
		return
	}
	if err := redisctl.NormalizeFlushConfirm(req.Confirm); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.Flush(ctx, db, redisQueryConn(r), req.Confirm)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

// readRedisJSONBody buffers one write body capped at 4 MiB. Empty bodies are
// allowed only for the backup create; malformed JSON is 422 redis_request_invalid.
func readRedisJSONBody(w http.ResponseWriter, r *http.Request, rid string, allowEmpty bool) ([]byte, bool) {
	limit := int64(maxFileWriteBytes)
	if r.ContentLength > limit {
		writePayloadTooLarge(w, rid, "the request body exceeds 4 MiB")
		return nil, false
	}
	if r.Body == nil {
		if allowEmpty {
			return nil, true
		}
		redisRequestInvalid(w, rid, "请求体不能为空")
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		redisRequestInvalid(w, rid, "无法读取请求体")
		return nil, false
	}
	if int64(len(raw)) > limit {
		writePayloadTooLarge(w, rid, "the request body exceeds 4 MiB")
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		if allowEmpty {
			return nil, true
		}
		redisRequestInvalid(w, rid, "请求体不能为空")
		return nil, false
	}
	return raw, true
}

// isRedisLargeWrite keeps the 1 MiB pre-auth gate from refusing a valid Redis
// key write before its own 4 MiB handler/approval bound runs.
func isRedisLargeWrite(r *http.Request) bool {
	switch r.URL.Path {
	case apiPathRedisKeys:
		return r.Method == http.MethodPost || r.Method == http.MethodPut
	case apiPathRedisKeysDelete, apiPathRedisKeysExpire, apiPathRedisFlush,
		apiPathRedisBackups:
		return r.Method == http.MethodPost
	case apiPathRedisConnections:
		return r.Method == http.MethodPost
	}
	return r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, apiPathRedisBackups+"/")
}

func redisRequestInvalid(w http.ResponseWriter, rid, msg string) {
	writeAPIError(w, http.StatusUnprocessableEntity, protocol.CodeRedisRequestInvalid, msg, rid)
}
