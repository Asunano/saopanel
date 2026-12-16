package api

// P9-5 read gate: the file manager is a full-root capability, so listing /root
// or reading state/secrets is administrator-only. Writes already check the
// principal in handleAgentWrite; this makes the matching read gate one call.

import "net/http"

// fileReadAllowed reports whether this read may reach the agent. Non-file kinds
// keep their existing role policy; a false answer has already written the 403.
func (o Options) fileReadAllowed(w http.ResponseWriter, r *http.Request, kind string) bool {
	if kind != "files" {
		return true
	}
	return o.adminOK(w, r)
}
