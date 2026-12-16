package agentcore

// Data-root wiring: the policy pair, the DSN secret store, the write pipeline
// and the upload staging. Kept beside, not inside, the constructor so
// api_server.go stays within the size budget.

import (
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
)

// wireDataRoot attaches the policy, secrets, write pipeline and upload staging
// to an absolute data root. It is separate from the constructor only because
// the constructor is already at the function-length budget.
func (s *APIServer) wireDataRoot(root string) {
	s.pol = policy.New(policy.Options{DataDir: root, FullRoot: s.fullRoot})
	if s.fullRoot {
		// Same layout, same floor, no root capability: a JWT client keeps the
		// allowlist and cannot reach state/secrets through /v1/files.
		s.polManaged = policy.New(policy.Options{DataDir: root})
	}
	s.dbsecrets = newDatabaseSecrets(root)
	s.wireFileWrites(root)
	s.wireUploads(root)
}

// wireConfiguredRoot binds the absolute install root, if one is configured. It
// is a helper so NewAPIServer stays inside the function budget.
func (s *APIServer) wireConfiguredRoot(a *Agent) {
	if root := strings.TrimSpace(a.opts.Root); root != "" && filepath.IsAbs(root) {
		s.wireDataRoot(root)
	}
}
