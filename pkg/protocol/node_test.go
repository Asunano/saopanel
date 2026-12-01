package protocol

import (
	"strings"
	"testing"
)

func TestNormalizeNodeID(t *testing.T) {
	valid := []string{"local", "node-1", "a.b_c:d", "N123", "  node-1  "}
	for _, raw := range valid {
		if id, err := NormalizeNodeID(raw); err != nil || id == "" {
			t.Fatalf("NormalizeNodeID(%q) = %q, %v", raw, id, err)
		}
	}
	invalid := []string{"", "*", "-node", "node/1", "node 1", "节点", strings.Repeat("a", MaxNodeIDLen+1)}
	for _, raw := range invalid {
		if _, err := NormalizeNodeID(raw); err == nil {
			t.Fatalf("NormalizeNodeID(%q) accepted", raw)
		}
	}
}
