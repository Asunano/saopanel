package mcp

// F6: a caller the transport could not authenticate must not mint an approval.
//
// The actor used to fall back to the shared name "mcp", which made an
// approval look like it belonged to everybody: D1 binds an approval to the
// principal that asked for it. A write without a principal is refused now.

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/core/approval"
)

// TestWriteWithoutPrincipalIsRefused is F6: the write is a 403, no approval
// is minted, and the tool never runs.
func TestWriteWithoutPrincipalIsRefused(t *testing.T) {
	srv, mod, appr := testServer(t)
	// An empty principal means the transport resolved no caller at all.
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.write","arguments":{"value":"x"}}}`, approval.Principal{})
	if status != http.StatusForbidden {
		t.Fatalf("write without a principal = %d %s", status, raw)
	}
	if code := resultCode(out); code != codeApprovalForbidden {
		t.Fatalf("write code = %q body=%s", code, raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("the write ran without a principal: wrote=%d", mod.wrote)
	}
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 0 {
		t.Fatalf("approvals = %d err=%v", len(list), err)
	}

	// A read needs no approval and no actor: it still runs.
	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"demo.read","arguments":{}}}`, approval.Principal{})
	if status != http.StatusOK || !strings.Contains(raw, `\"ok\":true`) {
		t.Fatalf("read without a principal = %d %s", status, raw)
	}
}
