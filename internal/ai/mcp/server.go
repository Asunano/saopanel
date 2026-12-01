// Package mcp exposes the panel's tool registry to MCP clients.
//
// The transport is a single JSON-RPC 2.0 POST, enough for Claude Code and
// Cursor's stdio-to-HTTP bridges. Read calls execute through the same invoke
// dispatcher as the browser; write calls first create an approval and answer
// 202. An approval nonce can be supplied on the retry, so external clients
// never get a bypass around the human gate.
//
// Authentication is outside this package. The HTTP transport resolves either
// a session or a Bearer API key and carries the resulting principal in the
// context; role, key flag and scopes are never read from the JSON-RPC body.
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/auth"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

const maxBody = 1 << 20

// Server implements the MCP JSON-RPC methods.
type Server struct {
	Registry   *registry.Registry
	Dispatcher *invoke.Dispatcher
	Approvals  *approval.Service
	Tools      func() ([]aitools.Tool, error)
	Version    string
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
	principal := principalFrom(ctx)
	if code, msg := deny(principal, owner, t); code != "" {
		resp.Result = permissionResult(code, msg)
		return http.StatusForbidden, resp
	}
	if t.Risk.NeedsApproval() && strings.TrimSpace(p.Approval) == "" {
		return s.ask(ctx, p, principal, t.Risk.String(), resp)
	}
	approvalToken, early := s.resolveApproval(ctx, p.Approval, resp)
	if early != nil {
		return early.status, early.resp
	}
	if s.Dispatcher == nil {
		resp.Error = &rpcError{Code: -32603, Message: "invoke dispatcher is not wired"}
		return http.StatusOK, resp
	}
	env, status := s.Dispatcher.Invoke(ctx, invoke.Request{
		Tool: p.Name, Args: args, Approval: approvalToken,
		Actor: principal.Actor, Role: principal.Role,
		APIKey: principal.APIKey, Scopes: principal.Scopes,
	})
	if env.OK {
		resp.Result = successResult(env.Data)
		return http.StatusOK, resp
	}
	if env.Error != nil && status == http.StatusForbidden &&
		env.Error.Code == invoke.CodePermissionDenied {
		resp.Result = permissionResult(env.Error.Code, env.Error.Msg)
		return status, resp
	}
	msg := "tool invocation failed"
	if env.Error != nil {
		msg = env.Error.Code + ": " + env.Error.Msg
	}
	resp.Result = errorResult(msg)
	if env.Error != nil && (status == http.StatusUnauthorized || status == http.StatusForbidden) {
		resp.Result = map[string]any{"isError": true, "code": env.Error.Code}
	}
	return http.StatusOK, resp
}

// principalFrom reads the authenticated caller carried by the transport. A
// caller that only set the legacy role key (module tests) still gets a
// principal; the empty role is the trusted in-process policy, never an
// anonymous HTTP request because the transport rejects that earlier.
func principalFrom(ctx context.Context) approval.Principal {
	p, ok := approval.PrincipalFrom(ctx)
	if !ok {
		p = approval.Principal{Role: approval.RoleFrom(ctx)}
	}
	if p.Actor == "" {
		p.Actor = "mcp"
	}
	return p
}

// deny applies the role and API-key scope policy before an approval is
// created. A call this principal can never execute must not become a human
// approval request.
func deny(p approval.Principal, module string, t tool.Tool) (string, string) {
	if !auth.CanTool(p.Role, module, t.Risk) {
		return invoke.CodePermissionDenied,
			"this principal may not run " + t.Risk.String() + " tools in module " + module
	}
	if p.APIKey && t.Risk == tool.RiskDestructive && !auth.AllowsDestructive(p.Scopes) {
		return invoke.CodePermissionDenied, "this api key may not run destructive tools"
	}
	return "", ""
}

type earlyResponse struct {
	status int
	resp   rpcResponse
}

// resolveApproval accepts either the nonce (the internal bearer) or the public
// approval id. An external MCP client sees only the id in the 202 response, so
// requiring it to fetch a nonce from a separate API would make the flow
// unusable. An id is translated to its nonce only after the row is approved.
func (s *Server) resolveApproval(ctx context.Context, raw string, resp rpcResponse) (string, *earlyResponse) {
	token := strings.TrimSpace(raw)
	if token == "" || s.Approvals == nil {
		return token, nil
	}
	a, err := s.Approvals.Get(ctx, token)
	if err != nil {
		return token, nil // not an id; let invoke classify the nonce
	}
	switch a.Status {
	case approval.Approved:
		return a.Nonce, nil
	case approval.Pending:
		resp.Result = map[string]any{
			"approval_required": true, "approval_id": a.ID, "status": "pending",
			"message": "管理员尚未批准；批准后用 approval_id 重试。",
		}
		return "", &earlyResponse{status: http.StatusAccepted, resp: resp}
	default:
		resp.Result = errorResult("approval is " + string(a.Status))
		return "", &earlyResponse{status: http.StatusOK, resp: resp}
	}
}

func (s *Server) ask(ctx context.Context, p toolCallParams, principal approval.Principal, risk string,
	resp rpcResponse) (int, rpcResponse) {
	if s.Approvals == nil {
		resp.Error = &rpcError{Code: -32603, Message: "approval service is not wired"}
		return http.StatusOK, resp
	}
	args := p.Arguments
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	a, err := s.Approvals.Create(ctx, approval.Request{
		Tool: p.Name, ArgsHash: approval.HashArgs(p.Name, args), Risk: risk,
		Actor: principal.Actor, Reason: "MCP external client requested a write",
	})
	if err != nil {
		resp.Error = &rpcError{Code: -32603, Message: err.Error()}
		return http.StatusOK, resp
	}
	resp.Result = map[string]any{
		"approval_required": true,
		"approval_id":       a.ID,
		"tool":              p.Name,
		"risk":              a.Risk,
		"expires_at":        a.ExpiresAt,
		"message":           "请管理员在面板批准；然后用同一参数，把 approval_id 填入 approval 字段重试。",
	}
	return http.StatusAccepted, resp
}

func successResult(data any) map[string]any {
	text, err := json.Marshal(data)
	if err != nil {
		text = []byte(`"tool returned unprintable data"`)
	}
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": string(text)}},
		"isError": false,
	}
}

func errorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": message}},
		"isError": true,
	}
}

// permissionResult keeps the stable code machine-readable and in the text, so
// both an MCP client and a human reading the transcript see the same refusal.
func permissionResult(code, message string) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": code + ": " + message}},
		"isError": true,
		"code":    code,
	}
}

func version(v string) string {
	if strings.TrimSpace(v) == "" {
		return "unknown"
	}
	return v
}

func writeRPC(w http.ResponseWriter, status int, body rpcResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
