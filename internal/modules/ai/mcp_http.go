package ai

import "net/http"

// MCP exposes the same handler at the top-level /mcp route. Authentication and
// role/scope checks belong to the mounting transport: /api/ai/mcp keeps the
// module's administrator gate, while top-level /mcp accepts any authenticated
// session or API key and lets the MCP server enforce per-tool policy.
func (m *Module) MCP() http.Handler {
	return http.HandlerFunc(m.handleMCP)
}

func (m *Module) handleMCP(w http.ResponseWriter, r *http.Request) {
	if m.mcp == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "mcp_unavailable",
			"MCP 出口尚未接线")
		return
	}
	m.mcp.ServeHTTP(w, r)
}
