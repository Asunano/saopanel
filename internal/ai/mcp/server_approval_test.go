package mcp

// The approval gate of /mcp: which key may write, which approval belongs to
// which principal, and who a consumed approval is attributed to.

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/core/invoke"
)

func TestOperatorKeyWritesButCannotDestroy(t *testing.T) {
	srv, mod, appr := testServer(t)
	// The destructive scope is what lets a key write at all (D2/F-10); the
	// operator role still caps the risk class at write, so destroy stays out.
	operator := approval.Principal{
		Actor: "key:ops", Role: "operator", APIKey: true,
		Scopes: []string{"destructive"},
	}
	args := `{"value":"x"}`
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`}}`, operator)
	if status != http.StatusAccepted {
		t.Fatalf("operator write = %d %s", status, raw)
	}
	id, _ := out["result"].(map[string]any)["approval_id"].(string)
	if id == "" {
		t.Fatalf("operator write approval = %s", raw)
	}
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 1 || list[0].Actor != "key:ops" {
		t.Fatalf("approval actor = %+v err=%v", list, err)
	}
	if _, err := appr.Approve(context.Background(), id, "admin"); err != nil {
		t.Fatal(err)
	}
	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`,"approval":"`+id+`"}}`, operator)
	if status != http.StatusOK || mod.wrote != 1 {
		t.Fatalf("operator approved write = %d wrote=%d %s", status, mod.wrote, raw)
	}

	status, out, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call",
		"params":{"name":"demo.destroy","arguments":{}}}`, operator)
	if status != http.StatusForbidden {
		t.Fatalf("operator destroy = %d %s", status, raw)
	}
	if code, _ := out["result"].(map[string]any)["code"].(string); code != "permission_denied" {
		t.Fatalf("operator destroy code = %v body=%s", out, raw)
	}
}

func TestAdminKeyWithoutScopeCannotDestroy(t *testing.T) {
	srv, mod, appr := testServer(t)
	adminKey := approval.Principal{Actor: "key:admin", Role: "admin", APIKey: true}
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.destroy","arguments":{}}}`, adminKey)
	if status != http.StatusForbidden {
		t.Fatalf("admin key destroy = %d %s", status, raw)
	}
	if code, _ := out["result"].(map[string]any)["code"].(string); code != "permission_denied" {
		t.Fatalf("admin key destroy code = %v body=%s", out, raw)
	}
	list, err := appr.List(context.Background(), 10)
	if err != nil || len(list) != 0 || mod.destroyed != 0 {
		t.Fatalf("admin key minted approval = %d destroyed=%d err=%v", len(list), mod.destroyed, err)
	}
}

func TestDestructiveScopeApprovesOnce(t *testing.T) {
	srv, mod, appr := testServer(t)
	adminKey := approval.Principal{
		Actor: "key:breakglass", Role: "admin", APIKey: true,
		Scopes: []string{"destructive"},
	}
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.destroy","arguments":{}}}`, adminKey)
	if status != http.StatusAccepted {
		t.Fatalf("destructive ask = %d %s", status, raw)
	}
	id, _ := out["result"].(map[string]any)["approval_id"].(string)
	if id == "" {
		t.Fatalf("destructive approval = %s", raw)
	}
	if _, err := appr.Approve(context.Background(), id, "admin"); err != nil {
		t.Fatal(err)
	}
	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"demo.destroy","arguments":{},"approval":"`+id+`"}}`, adminKey)
	if status != http.StatusOK || mod.destroyed != 1 {
		t.Fatalf("destructive run = %d destroyed=%d %s", status, mod.destroyed, raw)
	}
	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call",
		"params":{"name":"demo.destroy","arguments":{},"approval":"`+id+`"}}`, adminKey)
	if status != http.StatusOK || mod.destroyed != 1 || !strings.Contains(raw, "approval") {
		t.Fatalf("approval replay = %d destroyed=%d %s", status, mod.destroyed, raw)
	}
}

// auditRecorder captures the process-wide audit events so a test can assert
// who a consumption was attributed to.
type auditRecorder struct {
	mu     sync.Mutex
	events []audit.Event
}

func (r *auditRecorder) Emit(_ context.Context, ev audit.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, ev)
}

func (r *auditRecorder) find(event string) *audit.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.events) - 1; i >= 0; i-- {
		if r.events[i].Event == event {
			return &r.events[i]
		}
	}
	return nil
}

func resultCode(out map[string]any) string {
	result, _ := out["result"].(map[string]any)
	code, _ := result["code"].(string)
	return code
}

// TestApprovalBoundToRequestingPrincipal pins D1/F-09: an approval id is one
// principal's consent to one call, never a coupon. Bob cannot spend Alice's
// approval (pending or approved), Alice's row stays approved after Bob's
// attempts, and the consumption audit names the actor that actually spent it.
func TestApprovalBoundToRequestingPrincipal(t *testing.T) {
	srv, mod, appr := testServer(t)
	rec := &auditRecorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })

	alice := approval.Principal{Actor: "alice", Role: "admin"}
	bob := approval.Principal{Actor: "bob", Role: "admin"}
	args := `{"value":"x"}`
	call := func(p approval.Principal, approvalID string) (int, map[string]any, string) {
		body := `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"demo.write","arguments":` + args
		if approvalID != "" {
			body += `,"approval":"` + approvalID + `"`
		}
		return postAs(t, srv, body+`}}`, p)
	}

	status, out, raw := call(alice, "")
	if status != http.StatusAccepted {
		t.Fatalf("alice write = %d %s", status, raw)
	}
	id, _ := out["result"].(map[string]any)["approval_id"].(string)
	if id == "" {
		t.Fatalf("alice write approval = %s", raw)
	}

	// Pending is refused as well: Bob must not even learn that it is pending.
	status, out, raw = call(bob, id)
	if status != http.StatusForbidden || resultCode(out) != codeApprovalForbidden {
		t.Fatalf("bob pending = %d %s", status, raw)
	}

	if _, err := appr.Approve(context.Background(), id, "admin"); err != nil {
		t.Fatal(err)
	}
	status, out, raw = call(bob, id)
	if status != http.StatusForbidden || resultCode(out) != codeApprovalForbidden {
		t.Fatalf("bob approved = %d %s", status, raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("bob spent alice's approval: wrote=%d", mod.wrote)
	}
	if a, err := appr.Get(context.Background(), id); err != nil || a.Status != approval.Approved {
		t.Fatalf("approval after bob = %+v err=%v", a, err)
	}

	status, _, raw = call(alice, id)
	if status != http.StatusOK || mod.wrote != 1 {
		t.Fatalf("alice redemption = %d wrote=%d %s", status, mod.wrote, raw)
	}
	ev := rec.find("mcp.approval.consumed")
	if ev == nil || ev.Actor != "alice" || ev.ApprovalID != id ||
		ev.Extra["requested_by"] != "alice" {
		t.Fatalf("consumption audit = %+v", ev)
	}
}

// TestAPIKeyWithoutDestructiveScopeCannotWrite pins D2/F-10: /mcp applies the
// same rule as the module HTTP gate. A key without the destructive scope must
// not mint a write approval, must not execute the tool, and its catalogue must
// not advertise write tools.
func TestAPIKeyWithoutDestructiveScopeCannotWrite(t *testing.T) {
	srv, mod, appr := testServer(t)
	keys := []struct {
		name string
		p    approval.Principal
	}{
		{"admin key", approval.Principal{Actor: "key:admin", Role: "admin", APIKey: true}},
		{"operator key", approval.Principal{Actor: "key:ops", Role: "operator", APIKey: true}},
	}
	for _, tc := range keys {
		t.Run(tc.name, func(t *testing.T) {
			status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":12,"method":"tools/call",
				"params":{"name":"demo.write","arguments":{"value":"x"}}}`, tc.p)
			if status != http.StatusForbidden || resultCode(out) != invoke.CodePermissionDenied {
				t.Fatalf("write = %d %s", status, raw)
			}
			status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":13,"method":"tools/list"}`, tc.p)
			if status != http.StatusOK || !strings.Contains(raw, "demo.read") ||
				strings.Contains(raw, "demo.write") {
				t.Fatalf("tools/list = %d %s", status, raw)
			}
			list, err := appr.List(context.Background(), 10)
			if err != nil || len(list) != 0 {
				t.Fatalf("minted approvals = %d err=%v", len(list), err)
			}
			if mod.wrote != 0 {
				t.Fatalf("key wrote: %d", mod.wrote)
			}
		})
	}
}

// TestRawNonceIsNotAccepted pins the closed primitive: /mcp redeems the public
// approval id, never the nonce behind it. A 32-hex token (the nonce shape) is
// refused before the dispatcher can treat it as a bearer secret, so a leaked
// nonce cannot execute the write, and the approval stays spendable by id.
func TestRawNonceIsNotAccepted(t *testing.T) {
	srv, mod, appr := testServer(t)
	ctx := context.Background()
	adminKey := approval.Principal{
		Actor: "key:breakglass", Role: "admin", APIKey: true,
		Scopes: []string{"destructive"},
	}
	args := `{"value":"x"}`
	status, out, raw := postAs(t, srv, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`}}`, adminKey)
	if status != http.StatusAccepted {
		t.Fatalf("write ask = %d %s", status, raw)
	}
	id, _ := out["result"].(map[string]any)["approval_id"].(string)
	if id == "" {
		t.Fatalf("no approval id: %s", raw)
	}
	if _, err := appr.Approve(ctx, id, "admin"); err != nil {
		t.Fatal(err)
	}
	row, err := appr.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(row.Nonce) != 32 {
		t.Fatalf("nonce shape changed: %q", row.Nonce)
	}

	status, out, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":2,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`,"approval":"`+row.Nonce+`"}}`, adminKey)
	if status != http.StatusForbidden || resultCode(out) != "approval_nonce_not_accepted" {
		t.Fatalf("raw nonce = %d %s", status, raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("the raw nonce executed the tool: wrote=%d", mod.wrote)
	}
	if after, err := appr.Get(ctx, id); err != nil || after.Status != approval.Approved {
		t.Fatalf("the approval was consumed by the refused call: %+v err=%v", after, err)
	}

	// A nonce-shaped id is refused, but an unrelated token still reaches the
	// dispatcher and is classified there (unknown nonce, not a 403).
	status, out, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":3,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`,"approval":"not-a-nonce"}}`, adminKey)
	if status == http.StatusForbidden || resultCode(out) == "approval_nonce_not_accepted" {
		t.Fatalf("unrelated token = %d %s", status, raw)
	}
	if mod.wrote != 0 {
		t.Fatalf("unrelated token executed the tool: wrote=%d", mod.wrote)
	}

	// The id path still works after the refusals.
	status, _, raw = postAs(t, srv, `{"jsonrpc":"2.0","id":4,"method":"tools/call",
		"params":{"name":"demo.write","arguments":`+args+`,"approval":"`+id+`"}}`, adminKey)
	if status != http.StatusOK || mod.wrote != 1 {
		t.Fatalf("id redemption = %d wrote=%d %s", status, mod.wrote, raw)
	}
}
