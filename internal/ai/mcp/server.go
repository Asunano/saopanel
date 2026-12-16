// Package mcp exposes the panel's tool registry to MCP clients.
//
// The transport is a single JSON-RPC 2.0 POST, enough for Claude Code and
// Cursor's stdio-to-HTTP bridges. Read calls execute through the same invoke
// dispatcher as the browser; write calls first create an approval and answer
// 202. An approval nonce can be supplied on the retry, so external clients
// never get a bypass around the human gate. The approval stays bound to the
// principal that requested it: only that actor (for a key, that key) can
// redeem it.
//
// Authentication is outside this package. The HTTP transport resolves either
// a session or a Bearer API key and carries the resulting principal in the
// context; role, key flag and scopes are never read from the JSON-RPC body.
//
// This file owns the transport and the method dispatch; the approval gate lives
// in server_approval.go and the result encoders in server_result.go.
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/registry"
)

const maxBody = 1 << 20

// codeApprovalForbidden refuses an approval presented by a principal other than
// the one that requested it. It is distinct from permission_denied so a client
// can tell "this role may not run the tool" from "this approval is not yours".
const codeApprovalForbidden = "approval_forbidden"

// Server implements the MCP JSON-RPC methods.
type Server struct {
	Registry   *registry.Registry
	Dispatcher *invoke.Dispatcher
	Approvals  *approval.Service
	// Tools is the only tool catalogue this endpoint may expose: the AI
	// module's visibleTools, which already drops disabled modules and skills.
	// tools/list publishes it; tools/call checks it again (M-6).
	Tools   func() ([]aitools.Tool, error)
	Version string
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Approval  string          `json:"approval,omitempty"`
}

// ServeHTTP handles one JSON-RPC request. Authentication and the role/scope
// decision are intentionally outside: the HTTP transport resolves a session or
// API key into approval.Principal, and this handler only enforces the tool's
// risk class against that already-authenticated principal.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req rpcRequest
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(&req); err != nil {
		writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0",
			Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		writeRPC(w, http.StatusOK, rpcResponse{JSONRPC: "2.0", ID: req.ID,
			Error: &rpcError{Code: -32600, Message: "invalid request"}})
		return
	}
	if len(req.ID) == 0 {
		// A notification has no response. initialized is the common one.
		w.WriteHeader(http.StatusAccepted)
		return
	}
	status, resp := s.handle(r.Context(), req)
	writeRPC(w, status, resp)
}

func (s *Server) handle(ctx context.Context, req rpcRequest) (int, rpcResponse) {
	resp := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "saopanel", "version": version(s.Version)},
			"instructions":    "SAOP 服务器运维工具。写操作会返回 approval_id；批准后用同一参数加上 approval 字段重试。",
		}
		return http.StatusOK, resp
	case "ping":
		resp.Result = map[string]any{}
		return http.StatusOK, resp
	case "tools/list":
		return s.list(ctx, resp)
	case "tools/call":
		return s.call(ctx, req.Params, resp)
	default:
		resp.Error = &rpcError{Code: -32601, Message: "method not found"}
		return http.StatusOK, resp
	}
}

func (s *Server) list(ctx context.Context, resp rpcResponse) (int, rpcResponse) {
	if s.Tools == nil {
		resp.Error = &rpcError{Code: -32603, Message: "tool catalogue is not wired"}
		return http.StatusOK, resp
	}
	list, err := s.Tools()
	if err != nil {
		resp.Error = &rpcError{Code: -32603, Message: err.Error()}
		return http.StatusOK, resp
	}
	principal := principalFrom(ctx)
	out := make([]map[string]any, 0, len(list))
	for _, t := range list {
		// Do not advertise a capability this principal can never execute. The
		// call path repeats the same check, so a stale client cannot bypass it.
		owner, def, ok := s.Registry.FindTool(t.Name)
		if !ok {
			continue
		}
		if code, _ := deny(principal, owner, def); code != "" {
			continue
		}
		schema := t.Schema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		out = append(out, map[string]any{
			"name": t.Name, "description": t.Desc, "inputSchema": schema,
		})
	}
	resp.Result = map[string]any{"tools": out}
	return http.StatusOK, resp
}

func (s *Server) call(ctx context.Context, raw json.RawMessage, resp rpcResponse) (int, rpcResponse) {
	var p toolCallParams
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil || strings.TrimSpace(p.Name) == "" {
		resp.Error = &rpcError{Code: -32602, Message: "name is required"}
		return http.StatusOK, resp
	}
	args := p.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	owner, t, ok := s.Registry.FindTool(p.Name)
	if !ok {
		resp.Result = errorResult("tool not found: " + p.Name)
		return http.StatusOK, resp
	}
	if s.Registry.IsDisabled(owner) || s.Registry.Health(owner) != "ok" {
		resp.Result = errorResult("module " + owner + " is disabled or unhealthy")
		return http.StatusOK, resp
	}
	// The catalogue is the skill whitelist: the AI loop refuses a call whose
	// name is missing from this turn's visible tools (Session.Allowed), and a
	// disabled skill never reaches tools/list. The call path must apply the
	// same filter, or an external client that remembers a tool name keeps a
	// capability the operator switched off.
	enabled, err := s.toolEnabled(p.Name)
	if err != nil {
		resp.Error = &rpcError{Code: -32603, Message: err.Error()}
		return http.StatusOK, resp
	}
	if !enabled {
		resp.Result = errorResult("tool " + p.Name + " is disabled (its skill or module is off)")
		return http.StatusOK, resp
	}
	principal := principalFrom(ctx)
	if code, msg := deny(principal, owner, t); code != "" {
		resp.Result = permissionResult(code, msg)
		return http.StatusForbidden, resp
	}
	if t.Risk.NeedsApproval() {
		// A write is bound to the principal that asked for it, so it needs
		// one: an unknown caller has no actor to bind the approval to, and a
		// shared name would bind it to everybody (F-06).
		if principal.Actor == "" {
			resp.Result = permissionResult(codeApprovalForbidden,
				"this write has no authenticated principal; sign in or use an api key")
			return http.StatusForbidden, resp
		}
		if strings.TrimSpace(p.Approval) == "" {
			return s.ask(ctx, p, principal, t.Risk.String(), resp)
		}
	}
	return s.execute(ctx, p, args, principal, resp)
}
