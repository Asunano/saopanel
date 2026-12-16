package invoke

// The P9 root surfaces are registered for the role-gate tests: files.* and
// site.* run with the agent's FullRoot, so a browser role must never reach
// them through invoke.

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// registerRootModules publishes the two root namespaces on reg. It is shared
// with newDispatcher so the gate cases read against the production module
// names, not a stand-in.
func registerRootModules(t *testing.T, reg *registry.Registry) {
	t.Helper()
	if err := reg.Register(fakeModule{name: "files", tools: []tool.Tool{
		{
			Name: "files.read",
			Risk: tool.RiskRead,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"content": "root"}, nil
			},
		},
		{
			Name: "files.extract",
			Risk: tool.RiskWrite,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			},
		},
	}}); err != nil {
		t.Fatalf("register files: %v", err)
	}
	if err := reg.Register(fakeModule{name: "site", tools: []tool.Tool{
		{
			Name: "site.create",
			Risk: tool.RiskWrite,
			Call: func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"ok": true}, nil
			},
		},
	}}); err != nil {
		t.Fatalf("register site: %v", err)
	}
}
