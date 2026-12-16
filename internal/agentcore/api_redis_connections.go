package agentcore

// Remote Redis connection routes: GET /v1/redis/connections lists password-free
// views; POST creates one after PING and SSRF validation; DELETE asks for the
// connection id in ?confirm= before removing it. Every path under the prefix
// is claimed so a malformed child cannot fall through to another surface.

import (
	"net/http"
	"strings"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

func (s *APIServer) routeRedisConnectionsCollection(w http.ResponseWriter, r *http.Request, rid string) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.handleRedisConnectionsList(w, r, rid)
	case http.MethodPost:
		s.runRedisWrite(w, r, apiToolRedisConnectionWrite, http.MethodPost, rid,
			s.handleRedisConnectionCreate)
	default:
		writeMethodNotAllowed(w, rid, "GET, HEAD, POST")
	}
}

func (s *APIServer) routeRedisConnectionItem(w http.ResponseWriter, r *http.Request, rid string) {
	id, ok := redisConnectionIDFromPath(r.URL.Path)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return
	}
	if r.Method != http.MethodDelete {
		writeMethodNotAllowed(w, rid, http.MethodDelete)
		return
	}
	s.runRedisWrite(w, r, apiToolRedisConnectionDelete, http.MethodDelete, rid,
		func(w http.ResponseWriter, r *http.Request, rid string) {
			s.handleRedisConnectionDelete(w, r, rid, id)
		})
}

// redisConnectionIDFromPath extracts exactly one non-empty segment after the
// collection path. A raw extra slash is a different, unknown subpath.
func redisConnectionIDFromPath(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, apiPathRedisConnections+"/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	return rest, true
}

func (s *APIServer) handleRedisConnectionsList(w http.ResponseWriter, r *http.Request, rid string) {
	mgr, ok := s.redisBackend(w, rid)
	if !ok {
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	list, err := mgr.ListConnections(ctx)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	if list.Connections == nil {
		list.Connections = []protocol.RedisConnection{}
	}
	writeRedisData(w, http.StatusOK, list, rid)
}

func (s *APIServer) handleRedisConnectionCreate(w http.ResponseWriter, r *http.Request, rid string) {
	body, ok := readRedisJSONBody(w, r, rid, false)
	if !ok {
		return
	}
	var req protocol.RedisConnectionInput
	if err := decodeStrict(body, &req); err != nil {
		redisRequestInvalid(w, rid, "请求体不是有效的 Redis 连接 JSON")
		return
	}
	if err := redisctl.NormalizeConnectionInput(&req); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	result, err := s.redis.CreateConnection(ctx, req)
	if err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, result, rid)
}

func (s *APIServer) handleRedisConnectionDelete(w http.ResponseWriter, r *http.Request, rid, id string) {
	if err := redisctl.NormalizeConnectionID(id); err != nil {
		redisRequestInvalid(w, rid, "非法 Redis 连接 id")
		return
	}
	if r.URL.Query().Get("confirm") != id {
		redisConfirmInvalid(w, rid, "confirm 必须与连接 id 完全一致")
		return
	}
	ctx, cancel := redisActionContext(r.Context())
	defer cancel()
	if err := s.redis.DeleteConnection(ctx, id); err != nil {
		writeRedisError(w, rid, err)
		return
	}
	writeRedisData(w, http.StatusOK, protocol.RedisConnectionDeleteResult{Deleted: true}, rid)
}
