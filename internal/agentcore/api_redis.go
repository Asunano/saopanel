package agentcore

// The HTTP surface of Redis management (agent-api §9.16).
//
// Reads: GET /v1/redis/status, GET /v1/redis/keys (one SCAN page),
// GET /v1/redis/keys/{key}, GET /v1/redis/backups and the binary
// GET /v1/redis/backups/{name}/download.
// Writes: POST/PUT /v1/redis/keys, POST /v1/redis/keys/delete,
// POST /v1/redis/keys/expire, POST /v1/redis/flush, POST /v1/redis/backups and
// DELETE /v1/redis/backups/{name}. Every write spends an approval token; the
// BFF mints it and the route names the tool. Execution stays in the fixed
// redis.manage backend/redisctl; this file validates, dispatches and maps codes.
//
// Every path under /v1/redis is claimed: a write method on a read path answers
// 405 (the path exists, the method does not), and an unknown subpath answers
// 404 instead of falling through to another surface.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"saopanel/internal/redisctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	apiPathRedisStatus      = "/v1/redis/status"
	apiPathRedisKeys        = "/v1/redis/keys"
	apiPathRedisKeysDelete  = apiPathRedisKeys + "/delete"
	apiPathRedisKeysExpire  = apiPathRedisKeys + "/expire"
	apiPathRedisFlush       = "/v1/redis/flush"
	apiPathRedisBackups     = "/v1/redis/backups"
	apiPathRedisConnections = "/v1/redis/connections"
)

// routeRedis dispatches /v1/redis. Every path under it is claimed so a deeper
// or malformed one cannot fall through to another surface's 404.
func (s *APIServer) routeRedis(w http.ResponseWriter, r *http.Request, rid string) bool {
	p := r.URL.Path
	switch {
	case p == apiPathRedisStatus:
		if requireGET(w, r, rid) {
			s.handleRedisStatus(w, r, rid)
		}
	case p == apiPathRedisKeys:
		s.routeRedisKeysCollection(w, r, rid)
	case p == apiPathRedisKeysDelete:
		s.routeRedisKeyAction(w, r, rid, "delete")
	case p == apiPathRedisKeysExpire:
		s.routeRedisKeyAction(w, r, rid, "expire")
	case p == apiPathRedisFlush:
		s.routeRedisFlush(w, r, rid)
	case p == apiPathRedisBackups:
		s.routeRedisBackupsCollection(w, r, rid)
	case strings.HasPrefix(p, apiPathRedisBackups+"/"):
		s.routeRedisBackupChild(w, r, rid)
	case p == apiPathRedisConnections:
		s.routeRedisConnectionsCollection(w, r, rid)
	case strings.HasPrefix(p, apiPathRedisConnections+"/"):
		s.routeRedisConnectionItem(w, r, rid)
	case strings.HasPrefix(p, apiPathRedisKeys+"/"):
		s.routeRedisKey(w, r, rid)
	case p == "/v1/redis" || strings.HasPrefix(p, "/v1/redis/"):
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
	default:
		return false
	}
	return true
}

// routeRedisKey answers GET/HEAD /v1/redis/keys/{key}. The key is exactly one
// path segment; a key containing "/" travels escaped (%2F), so an unescaped
// extra slash is a malformed route, not a key.
func (s *APIServer) routeRedisKey(w http.ResponseWriter, r *http.Request, rid string) {
	key := redisKeyFromPath(r)
	if key == "" {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleRedisValue(w, r, rid, key)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD")
	}
}

// handleRedisStatus answers GET /v1/redis/status.
func (s *APIServer) handleRedisStatus(w http.ResponseWriter, r *http.Request, rid string) {
	s.writeRedisResult(w, r, rid,
		protocol.RedisManageRequest{Action: protocol.RedisActionStatus})
}

// handleRedisKeys answers GET /v1/redis/keys?db=&match=&cursor= with one SCAN
// page from the selected database (default 0).
func (s *APIServer) handleRedisKeys(w http.ResponseWriter, r *http.Request, rid string) {
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return
	}
	q := r.URL.Query()
	s.writeRedisResult(w, r, rid, protocol.RedisManageRequest{
		Action: protocol.RedisActionScan, DB: db, Match: q.Get("match"), Cursor: q.Get("cursor"),
	})
}

// handleRedisValue answers GET /v1/redis/keys/{key}?db= from the selected
// database (default 0).
func (s *APIServer) handleRedisValue(w http.ResponseWriter, r *http.Request, rid, key string) {
	db, ok := redisQueryDB(w, r, rid)
	if !ok {
		return
	}
	s.writeRedisResult(w, r, rid,
		protocol.RedisManageRequest{Action: protocol.RedisActionValue, DB: db, Key: key})
}

// writeRedisResult normalises one request, dispatches it through the shared
// backend and writes the envelope. Validation failures never reach redis-cli.
func (s *APIServer) writeRedisResult(w http.ResponseWriter, r *http.Request, rid string,
	req protocol.RedisManageRequest) {
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	if err := redisctl.NormalizeManageRequest(&req); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	data, err := dispatchRedis(ctx, mgr, req, redisQueryConn(r))
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, data, rid)
}

// redisQueryDB parses the optional db query parameter and answers the shared
// 422 on failure.
func redisQueryDB(w http.ResponseWriter, r *http.Request, rid string) (int, bool) {
	db, err := redisctl.NormalizeDB(r.URL.Query().Get("db"))
	if err != nil {
		writeRedisError(w, rid, redisctl.Coded(protocol.CodeRedisRequestInvalid, "db 必须是 0..255"))
		return 0, false
	}
	return db, true
}

// redisQueryConn is the parsed ?conn= remote connection id. Empty means the
// local instance; a non-empty value is handed to the manager, which answers
// redis_connection_not_found until remote connections land.
func redisQueryConn(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("conn"))
}

func writeRedisData(w http.ResponseWriter, status int, data any, rid string) {
	writeAPIJSON(w, status, agentapi.Envelope{OK: true, Data: data, RequestID: rid})
}

// redisBackend is the fail-closed gate: a server with no manager answers 503
// redis_unavailable instead of pretending Redis is absent.
func (s *APIServer) redisBackend(w http.ResponseWriter, rid string) (redisManager, bool) {
	if s.redis == nil {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeRedisUnavailable,
			"Redis 管理器未初始化", rid)
		return nil, false
	}
	return s.redis, true
}

// redisKeyFromPath returns the decoded key after /v1/redis/keys/. Exactly one
// escaped segment is accepted: %2F stays inside the key, while a raw extra "/"
// is a malformed route (the caller answers 404), and an empty segment is the
// collection route.
func redisKeyFromPath(r *http.Request) string {
	escaped := r.URL.EscapedPath()
	if !strings.HasPrefix(escaped, apiPathRedisKeys+"/") {
		return ""
	}
	segment := strings.TrimPrefix(escaped, apiPathRedisKeys+"/")
	if segment == "" || strings.Contains(segment, "/") {
		return ""
	}
	key, err := url.PathUnescape(segment)
	if err != nil {
		return ""
	}
	return key
}

// writeRedisError maps a backend failure onto the §5.4 envelope. The code is
// the one redisctl assigned; an uncoded deadline is redis_timeout and anything
// else is redis_error, so a client always sees a stable redis_* code.
func writeRedisError(w http.ResponseWriter, rid string, err error) {
	code := redisctl.CodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeRedisTimeout
		} else {
			code = protocol.CodeRedisError
		}
	}
	writeAPIError(w, redisHTTPStatus(code), code, err.Error(), rid)
}

// redisHTTPStatus is this surface's stable code -> HTTP map: malformed input is
// 422, conflicts 409, missing resources 404, an unavailable Redis or CLI 503,
// a timeout 504 and an execution failure 502.
func redisHTTPStatus(code string) int {
	switch code {
	case protocol.CodeRedisKeyExists, protocol.CodeRedisTypeMismatch,
		protocol.CodeRedisBusy, protocol.CodeRedisConnectionExists:
		return http.StatusConflict
	case protocol.CodeRedisKeyNotFound, protocol.CodeRedisBackupNotFound,
		protocol.CodeRedisConnectionNotFound:
		return http.StatusNotFound
	case protocol.CodeRedisKeyInvalid, protocol.CodeRedisUnsupported,
		protocol.CodeRedisRequestInvalid, protocol.CodeRedisConfirmInvalid,
		protocol.CodeRedisBackupInvalid, protocol.CodeRedisConnectionFailed:
		return http.StatusUnprocessableEntity
	case protocol.CodeRedisUnavailable, protocol.CodeRedisCLIMissing,
		protocol.CodeRedisAuthFailed, protocol.CodeRedisAdminRequired:
		return http.StatusServiceUnavailable
	case protocol.CodeRedisTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}
