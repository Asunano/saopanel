package protocol

// Node identity accepted by the panel-facing API. Agent IDs are opaque, but
// the API must not let a caller put arbitrary text (or a future fan-out "*")
// into a job or audit row.

import (
	"fmt"
	"strings"
)

const (
	// DefaultNodeID is the jobs table's "run on the local/latest node" sentinel.
	// It is not a node the hub can address explicitly.
	DefaultNodeID = "local"
	// MaxNodeIDLen bounds every node selector before it reaches SQLite or a
	// WebSocket frame.
	MaxNodeIDLen = 128

	// CodeNodeNotFound means an explicit node id has never been registered.
	CodeNodeNotFound = "node_not_found"
)

// NormalizeNodeID trims and validates a node selector. Allowed ids are an
// ASCII letter/digit followed by letters, digits, '.', '_', ':' or '-'.
// Empty, "*", path separators, whitespace and control characters are rejected.
func NormalizeNodeID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" {
		return "", fmt.Errorf("node_id is required")
	}
	if len(id) > MaxNodeIDLen {
		return "", fmt.Errorf("node_id is longer than %d bytes", MaxNodeIDLen)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if i > 0 {
			ok = ok || c == '.' || c == '_' || c == ':' || c == '-'
		}
		if !ok {
			return "", fmt.Errorf("node_id contains an invalid character")
		}
	}
	return id, nil
}
