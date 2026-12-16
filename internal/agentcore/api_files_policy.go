package agentcore

// The policy a file request may act under. Kept out of api_files.go, which is
// at the size budget, and shared by every read surface that accepts a caller
// path (list, stat, content, download, properties, search, roots).

import (
	"net/http"

	"saopanel/internal/core/policy"
)

// filePolicy is the policy this request may act under. FullRoot is the
// local-administrator capability: the agent's own static token gets the whole
// filesystem, but a read-only client JWT (P5b) keeps the managed allowlist it
// had before P9, so a second panel's read credential cannot reach
// state/secrets, the panel DB or the agent token (M-1). No identity in the
// context fails closed to the managed policy.
func (s *APIServer) filePolicy(r *http.Request) *policy.Policy {
	if s.polManaged == nil {
		return s.pol
	}
	if ident, ok := APIIdentityFromContext(r.Context()); ok && ident.Auth == apiAuthStatic {
		return s.pol
	}
	return s.polManaged
}

// fileAPIWired is the fail-closed gate: a server built without a data root has
// no policy, so no file path may be answered. 503 tells the panel the feature
// is unavailable rather than that a path was denied.
func (s *APIServer) fileAPIWired(w http.ResponseWriter, rid string) bool {
	if s.pol != nil {
		return true
	}
	writeAPIError(w, http.StatusServiceUnavailable, "file_not_wired",
		"file API is not wired to a data root", rid)
	return false
}
