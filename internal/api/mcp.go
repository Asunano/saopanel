package api

import "net/http"

// MCPModule is the optional registry surface for the panel's MCP endpoint.
// The registry aggregates enabled modules; the transport never imports one.
type MCPModule interface {
	MCPHandler() http.Handler
}

func (o Options) handleRootMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, r)
		return
	}
	if !o.DevMode && o.Auth == nil {
		// requireAuth intentionally allows a nil Auth for tests and -dev
		// builds. The MCP surface must never inherit that as anonymous access.
		writeError(w, http.StatusServiceUnavailable, "internal",
			"authentication is not wired")
		return
	}
	var (
		h           http.Handler
		unavailable string
	)
	if provider, ok := o.Modules.(MCPModule); !ok {
		unavailable = "MCP endpoint is not wired"
	} else if h = provider.MCPHandler(); h == nil {
		unavailable = "MCP endpoint is disabled"
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h == nil {
			writeError(w, http.StatusServiceUnavailable, "mcp_unavailable", unavailable)
			return
		}
		h.ServeHTTP(w, r)
	})
	// API keys and interactive sessions both authenticate here. The principal
	// (role, key flag, scopes) travels in context; the MCP server must not
	// invent a role or read one from the JSON-RPC body.
	chain := o.requireAuth(o.requireSessionCSRF(withApprovalActor(inner)))
	chain.ServeHTTP(w, r)
}
