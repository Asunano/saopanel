package api

// The Redis management write surface on the panel side. The reads stay on the
// generic agent read proxy (nodes_proxy.go, "redis" in agentReadKinds); these
// exact routes claim the mutations and the streaming backup download before the
// wildcard, mint the approval the agent checks, and never let a wrong method
// fall into the buffered read proxy.
//
// Allowed method+path pairs (both /api/v1/... and /api/nodes/{id}/v1/...):
//
//	POST   /v1/redis/keys                 redis.key.write (write)
//	PUT    /v1/redis/keys                 redis.key.write (write)
//	POST   /v1/redis/keys/delete          redis.key.delete (destructive)
//	POST   /v1/redis/keys/expire          redis.key.write (write)
//	POST   /v1/redis/flush                redis.flush (destructive)
//	POST   /v1/redis/backups              redis.backup (write)
//	DELETE /v1/redis/backups/{name}       redis.backup.delete (destructive)
//	GET    /v1/redis/backups/{name}/download  streamed, no approval
//	POST   /v1/redis/connections          redis.connection.write (write)
//	DELETE /v1/redis/connections/{id}     redis.connection.delete (destructive)

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"saopanel/internal/bff"
)

const (
	agentRedisKeysPath        = "/v1/redis/keys"
	agentRedisKeysDeletePath  = agentRedisKeysPath + "/delete"
	agentRedisKeysExpirePath  = agentRedisKeysPath + "/expire"
	agentRedisFlushPath       = "/v1/redis/flush"
	agentRedisBackupsPath     = "/v1/redis/backups"
	agentRedisConnectionsPath = "/v1/redis/connections"
	agentRedisDownloadAction  = "download"

	// The approval tools the agent's route table names.
	agentRedisKeyWriteTool         = "redis.key.write"
	agentRedisKeyDeleteTool        = "redis.key.delete"
	agentRedisFlushTool            = "redis.flush"
	agentRedisBackupTool           = "redis.backup"
	agentRedisBackupDeleteTool     = "redis.backup.delete"
	agentRedisConnectionWriteTool  = "redis.connection.write"
	agentRedisConnectionDeleteTool = "redis.connection.delete"

	// The agent bounds ordinary Redis writes with a 20s action context and the
	// backup create with 15m; the panel budget outlasts each by one margin so a
	// slow operation reports the agent's answer instead of a premature 504.
	agentRedisWriteTimeout  = 25 * time.Second
	agentRedisBackupTimeout = 15*time.Minute + 30*time.Second
)

type agentRedisWrite struct {
	tool, risk string
	timeout    time.Duration
}

func redisWriteRoute(tool, risk string) agentRedisWrite {
	return agentRedisWrite{tool: tool, risk: risk, timeout: agentRedisWriteTimeout}
}

// mountAgentRedisWriteRoutes mounts the exact Redis mutation and download
// routes in both address shapes. It runs before the generic /v1/redis/* read
// proxy so a write path is never buffered as a read.
func mountAgentRedisWriteRoutes(r chi.Router, o Options) {
	for _, prefix := range []string{"/nodes/{id}", ""} {
		keys := prefix + agentRedisKeysPath
		r.HandleFunc(keys, o.handleAgentRedisKeysCollection)
		r.HandleFunc(prefix+agentRedisKeysDeletePath, o.handleAgentRedisKeysAction(agentRedisKeysDeletePath))
		r.HandleFunc(prefix+agentRedisKeysExpirePath, o.handleAgentRedisKeysAction(agentRedisKeysExpirePath))
		r.HandleFunc(prefix+agentRedisFlushPath, o.handleAgentRedisWrite)
		r.HandleFunc(prefix+agentRedisBackupsPath, o.handleAgentRedisBackupsCollection)
		r.HandleFunc(prefix+agentRedisBackupsPath+"/{name}", o.handleAgentRedisWrite)
		r.HandleFunc(prefix+agentRedisBackupsPath+"/{name}/"+agentRedisDownloadAction,
			o.handleAgentRedisBackupDownload)
		r.HandleFunc(prefix+agentRedisConnectionsPath, o.handleAgentRedisConnectionsCollection)
		r.HandleFunc(prefix+agentRedisConnectionsPath+"/{conn_id}", o.handleAgentRedisWrite)
	}
}

// handleAgentRedisConnectionsCollection keeps GET/HEAD on the read proxy and
// hands POST to the exact Redis write table.
func (o Options) handleAgentRedisConnectionsCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		o.proxyAgentRedisRead(w, r, agentRedisConnectionsPath)
		return
	}
	o.handleAgentRedisWrite(w, r)
}

// handleAgentRedisKeysCollection keeps GET/HEAD on the read proxy and hands
// every mutation to the exact Redis write table.
func (o Options) handleAgentRedisKeysCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		o.proxyAgentRedisRead(w, r, agentRedisKeysPath)
		return
	}
	o.handleAgentRedisWrite(w, r)
}

// handleAgentRedisKeysAction handles /keys/delete and /keys/expire, whose GET
// paths are also a single-segment key read for a key literally named "delete"
// or "expire".
func (o Options) handleAgentRedisKeysAction(agentPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			o.proxyAgentRedisRead(w, r, agentPath)
			return
		}
		o.handleAgentRedisWrite(w, r)
	}
}

func (o Options) handleAgentRedisBackupsCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		o.proxyAgentRedisRead(w, r, agentRedisBackupsPath)
		return
	}
	o.handleAgentRedisWrite(w, r)
}

// proxyAgentRedisRead forwards a GET/HEAD Redis read from an exact route with a
// fixed agent path, using the same node resolution and headers as the wildcard
// read proxy.
func (o Options) proxyAgentRedisRead(w http.ResponseWriter, r *http.Request, agentPath string) {
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:   r.Method,
		NodeID:   id,
		Path:     agentPath,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentReadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// handleAgentRedisWrite proxies one documented Redis mutation. The exact
// method/path table rejects anything else before a body is read or an approval
// minted; the admin gate runs first, like every other v1 write.
func (o Options) handleAgentRedisWrite(w http.ResponseWriter, r *http.Request) {
	if !o.adminOK(w, r) {
		return
	}
	agentPath, route, ok := agentRedisWritePath(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only the documented Redis write endpoints are proxied")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	body, ok := readAgentWriteBody(w, r)
	if !ok {
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := o.BFF.Do(ctx, addr, bff.ProxyRequest{
		Method:    r.Method,
		NodeID:    id,
		Path:      agentPath,
		RawQuery:  r.URL.RawQuery,
		Header:    forwardAgentHeaders(r.Header, agentWriteHeaders),
		Timeout:   route.timeout,
		BodyBytes: body,
		Approval: &bff.ApprovalRequest{
			NodeID: id, Tool: route.tool, Risk: route.risk, Actor: agentWriteActor(r),
		},
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	o.writeAgentReadResponse(w, r, id, resp)
}

// agentRedisWritePath maps the request to the exact agent route and approval
// class. The path suffix is what the router mounted; the host prefix differs by
// address shape only.
func agentRedisWritePath(r *http.Request) (string, agentRedisWrite, bool) {
	idx := strings.Index(r.URL.Path, "/v1/redis")
	if idx < 0 {
		return "", agentRedisWrite{}, false
	}
	agentPath := r.URL.Path[idx:]
	switch {
	case agentPath == agentRedisKeysPath && r.Method == http.MethodPost:
		return agentPath, redisWriteRoute(agentRedisKeyWriteTool, bff.ApprovalRiskWrite), true
	case agentPath == agentRedisKeysPath && r.Method == http.MethodPut:
		return agentPath, redisWriteRoute(agentRedisKeyWriteTool, bff.ApprovalRiskWrite), true
	case agentPath == agentRedisKeysDeletePath && r.Method == http.MethodPost:
		return agentPath, redisWriteRoute(agentRedisKeyDeleteTool, bff.ApprovalRiskDestructive), true
	case agentPath == agentRedisKeysExpirePath && r.Method == http.MethodPost:
		return agentPath, redisWriteRoute(agentRedisKeyWriteTool, bff.ApprovalRiskWrite), true
	case agentPath == agentRedisFlushPath && r.Method == http.MethodPost:
		return agentPath, redisWriteRoute(agentRedisFlushTool, bff.ApprovalRiskDestructive), true
	case agentPath == agentRedisConnectionsPath && r.Method == http.MethodPost:
		return agentPath, redisWriteRoute(agentRedisConnectionWriteTool, bff.ApprovalRiskWrite), true
	case strings.HasPrefix(agentPath, agentRedisConnectionsPath+"/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(agentPath, agentRedisConnectionsPath+"/")
		if !validAgentRedisConnectionID(id) {
			return "", agentRedisWrite{}, false
		}
		return agentPath, redisWriteRoute(agentRedisConnectionDeleteTool, bff.ApprovalRiskDestructive), true
	case agentPath == agentRedisBackupsPath && r.Method == http.MethodPost:
		return agentPath, agentRedisWrite{
			tool: agentRedisBackupTool, risk: bff.ApprovalRiskWrite,
			timeout: agentRedisBackupTimeout,
		}, true
	case strings.HasPrefix(agentPath, agentRedisBackupsPath+"/") && r.Method == http.MethodDelete:
		name := strings.TrimPrefix(agentPath, agentRedisBackupsPath+"/")
		if !validAgentRedisBackupName(name) {
			return "", agentRedisWrite{}, false
		}
		return agentRedisBackupsPath + "/" + name,
			redisWriteRoute(agentRedisBackupDeleteTool, bff.ApprovalRiskDestructive), true
	default:
		return "", agentRedisWrite{}, false
	}
}

// handleAgentRedisBackupDownload streams GET/HEAD /v1/redis/backups/{name}/download
// without buffering the RDB: the bytes go straight through copyAgentDownload.
func (o Options) handleAgentRedisBackupDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"only GET and HEAD are supported here")
		return
	}
	if !o.adminOK(w, r) {
		return
	}
	name, ok := agentRedisBackupParam(r)
	if !ok {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed",
			"the backup name must be one path segment")
		return
	}
	id, addr, status, code, msg := o.agentReadNode(r)
	if code != "" {
		writeError(w, status, code, msg)
		return
	}
	client, ok := o.streamBFF()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "agent_api_unavailable",
			"the panel BFF cannot open a stream")
		return
	}
	ctx := bff.WithRequestID(r.Context(), middleware.GetReqID(r.Context()))
	resp, err := client.Stream(ctx, addr, bff.ProxyRequest{
		Method:   r.Method,
		NodeID:   id,
		Path:     agentRedisBackupsPath + "/" + name + "/" + agentRedisDownloadAction,
		RawQuery: r.URL.RawQuery,
		Header:   forwardAgentHeaders(r.Header, agentDownloadHeaders),
	})
	if err != nil {
		o.writeInventoryFailure(w, err)
		return
	}
	if resp.Body == nil {
		writeError(w, http.StatusBadGateway, "proxy_failed",
			"the node agent download has no body")
		return
	}
	defer func() { _ = resp.Body.Close() }()
	o.copyAgentDownload(w, r, id, resp)
}

func agentRedisBackupParam(r *http.Request) (string, bool) {
	raw := chi.URLParam(r, "name")
	if raw == "" {
		return "", false
	}
	name := raw
	if r.URL.RawPath != "" {
		decoded, err := url.PathUnescape(raw)
		if err != nil {
			return "", false
		}
		name = decoded
	}
	if !validAgentRedisBackupName(name) {
		return "", false
	}
	return name, true
}

func validAgentRedisConnectionID(id string) bool {
	if id == "" || id == "local" || len(id) > 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		if i > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

func validAgentRedisBackupName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 128 {
		return false
	}
	return !strings.ContainsAny(name, `/\?#`)
}
