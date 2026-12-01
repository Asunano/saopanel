package loop

import (
	"context"
	"encoding/json"
	"testing"

	"saopanel/internal/ai/client"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/registry"
)

func TestApprovalCarriesNode(t *testing.T) {
	r := newLoop(&loopApprovals{}, &loopInvoker{})
	r.reg = registry.New()
	s := r.store.Create("sess_node")
	emit, evs := capture()
	ctx := nodehub.WithNodeID(context.Background(), "node-a")
	call := client.ToolCall{ID: "call_1", Name: "file.write",
		Args: json.RawMessage(`{"path":"/tmp/a","content":"x"}`)}
	suspend, err := r.askApproval(ctx, s, call, "card_1", `{"path":"/tmp/a"}`, "write", emit)
	if err != nil || !suspend {
		t.Fatalf("askApproval = %v, %v", suspend, err)
	}
	if s.Pending == nil || s.Pending.Node != "node-a" {
		t.Fatalf("pending = %+v", s.Pending)
	}
	if len(*evs) != 1 {
		t.Fatalf("frames = %+v", *evs)
	}
	payload := (*evs)[0].data.(approvalPayload)
	if payload.Node != "node-a" {
		t.Fatalf("approval payload node = %q", payload.Node)
	}
}

func TestPendingNodeRebindsResumeContext(t *testing.T) {
	ctx := bindPendingNode(context.Background(), &Pending{Node: "node-b"})
	id, ok := nodehub.NodeIDFromContext(ctx)
	if !ok || id != "node-b" {
		t.Fatalf("resume node = %q (ok=%v)", id, ok)
	}
}

func TestApprovalWithoutNodeKeepsFallback(t *testing.T) {
	ctx := bindPendingNode(context.Background(), &Pending{})
	if _, ok := nodehub.NodeIDFromContext(ctx); ok {
		t.Fatal("empty pending node produced a selector")
	}
}
