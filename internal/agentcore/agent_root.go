package agentcore

import (
	"path/filepath"
	"strings"

	"saopanel/internal/paths"
)

// agentRoot is the install root every agent-owned directory hangs off: the
// configured root, else the data dir on a bare agent install, else the
// compile-time default.
func agentRoot(o Options) string {
	if strings.TrimSpace(o.Root) != "" {
		return filepath.Clean(o.Root)
	}
	if strings.TrimSpace(o.DataDir) != "" {
		return filepath.Clean(o.DataDir)
	}
	return paths.Root()
}
