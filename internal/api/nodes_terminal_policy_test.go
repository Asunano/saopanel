package api

// The container ticket is a Docker write: POST /api/v1/terminal/tickets must
// apply docker.enabled and docker.allowed_containers before the agent mints
// anything. These tests pin the four policy answers (viewer/operator, disabled,
// allowlisted, refused) and the guarantee that a refused container never gets a
// ticket, so the WebSocket has no credential to spend.

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"saopanel/internal/auth"
	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

// ticketBFF answers each proxy path from a fixed table and records every
// request, so a test can tell an inspect from a mint.
type ticketBFF struct {
	replies  map[string]bff.Response
	requests []bff.ProxyRequest
}

func (f *ticketBFF) Inventory(context.Context, string, string, string, string) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func (f *ticketBFF) Do(_ context.Context, _ string, pr bff.ProxyRequest) (bff.Response, error) {
	f.requests = append(f.requests, pr)
	if resp, ok := f.replies[pr.Path]; ok {
		return resp, nil
	}
	return bff.Response{Status: http.StatusNotFound}, nil
}

func (f *ticketBFF) paths() []string {
	out := make([]string, 0, len(f.requests))
	for _, req := range f.requests {
		out = append(out, req.Method+" "+req.Path)
	}
	return out
}

func (f *ticketBFF) minted() bool {
	for _, req := range f.requests {
		if req.Path == "/v1/terminal/tickets" {
			return true
		}
	}
	return false
}

func newTicketPolicyHandler(policy *DockerPolicy, client InventoryBFF) http.Handler {
	return New(Options{
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		DevMode: true,
		Nodes:   newProxyNodes(),
		BFF:     client,
		Docker:  policy,
	})
}

func doTicketAs(t *testing.T, h http.Handler, role, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if role != "" {
		ctx := context.WithValue(req.Context(), userKey{}, auth.User{Username: "u", Role: role})
		req = req.WithContext(ctx)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func ticketMintReply() bff.Response {
	return bff.Response{
		Status:      http.StatusCreated,
		Body:        terminalTicketEnvelopeBody(),
		ContentType: "application/json; charset=utf-8",
	}
}

func TestTerminalTicketContainerNeedsAdminRole(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowAll: true}
	// A -dev build presents an anonymous call as the dev admin, which is why
	// the fixture injects a real principal; the two non-admin roles are the
	// ones production must refuse.
	for _, role := range []string{"viewer", "operator"} {
		client := &ticketBFF{replies: map[string]bff.Response{"/v1/terminal/tickets": ticketMintReply()}}
		h := newTicketPolicyHandler(policy, client)
		rec := doTicketAs(t, h, role, "/api/v1/terminal/tickets", `{"target":"web","shell":"sh"}`)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("role %q = %d %s", role, rec.Code, rec.Body.String())
		}
		if decodedErrorCode(t, rec) != "admin_required" {
			t.Fatalf("role %q code = %q", role, decodedErrorCode(t, rec))
		}
		if len(client.requests) != 0 {
			t.Fatalf("role %q reached the agent: %v", role, client.paths())
		}
	}
}

func TestTerminalTicketContainerNeedsDockerEnabled(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{"/v1/terminal/tickets": ticketMintReply()}}
	h := newTicketPolicyHandler(&DockerPolicy{Enabled: false}, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"web","shell":"sh"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("disabled = %d %s", rec.Code, rec.Body.String())
	}
	if code := decodedErrorCode(t, rec); code != protocol.CodeDockerDisabled {
		t.Fatalf("code = %q", code)
	}
	if client.minted() {
		t.Fatal("a disabled Docker module minted a container ticket")
	}
}

func TestTerminalTicketNilDockerPolicyClosesContainers(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{"/v1/terminal/tickets": ticketMintReply()}}
	h := newTicketPolicyHandler(nil, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"web"}`)
	if rec.Code != http.StatusServiceUnavailable || decodedErrorCode(t, rec) != protocol.CodeDockerDisabled {
		t.Fatalf("nil policy = %d %s", rec.Code, rec.Body.String())
	}
	if client.minted() {
		t.Fatal("a nil Docker policy minted a container ticket")
	}
}

func TestTerminalTicketHostShellIgnoresDockerPolicy(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{"/v1/terminal/tickets": ticketMintReply()}}
	h := newTicketPolicyHandler(&DockerPolicy{Enabled: false}, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("host shell = %d %s", rec.Code, rec.Body.String())
	}
	if len(client.requests) != 1 || client.requests[0].Path != "/v1/terminal/tickets" {
		t.Fatalf("requests = %v", client.paths())
	}
}

func TestTerminalTicketAllowlistedContainerMints(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/web": {Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"web","state":"running"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"web","shell":"bash"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("allowlisted = %d %s", rec.Code, rec.Body.String())
	}
	// The target is resolved once, so the allowlist and the run state are
	// decided on the container the agent describes.
	want := []string{"GET /v1/containers/web", "POST /v1/terminal/tickets"}
	got := client.paths()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("requests = %v", got)
	}
}

func TestTerminalTicketDisallowedContainerMintsNothing(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/other": {Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{"name":"other"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(policy, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"other"}`)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "permission_denied" {
		t.Fatalf("disallowed = %d %s", rec.Code, rec.Body.String())
	}
	if got := client.paths(); len(got) != 1 || got[0] != "GET /v1/containers/other" {
		t.Fatalf("requests = %v", got)
	}
	if client.minted() {
		t.Fatal("a disallowed container received a ticket; the WebSocket could start it")
	}
}

// TestTerminalTicketIDMatchingPrefixEntryIsResolved keeps an id that happens to
// match a prefix entry (db* against db1234…) from passing as a name.
func TestTerminalTicketIDMatchingPrefixEntryIsResolved(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"db*"}}
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/db1234567890": {Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"secret","state":"running"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(policy, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"db1234567890","shell":"sh"}`)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "permission_denied" {
		t.Fatalf("prefixed id = %d %s", rec.Code, rec.Body.String())
	}
	if got := client.paths(); len(got) != 1 || got[0] != "GET /v1/containers/db1234567890" {
		t.Fatalf("requests = %v", got)
	}
	if client.minted() {
		t.Fatal("an id that matched a prefix entry received a ticket")
	}
}

// TestTerminalTicketManagedAppContainerMints pins the module's second allowlist
// source: a container this panel created for an installed app stays manageable
// even when its name is not in docker.allowed_containers.
func TestTerminalTicketManagedAppContainerMints(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/abc": {Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"saopanel-demo","managed":true,` +
				`"app_id":"demo","state":"running"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"abc","shell":"sh"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("managed app container = %d %s", rec.Code, rec.Body.String())
	}
	if !client.minted() {
		t.Fatal("the managed app container received no ticket")
	}
}

// TestTerminalTicketStoppedContainerRefused answers like the module path: a
// stopped container gets no ticket, instead of failing at the WebSocket.
func TestTerminalTicketStoppedContainerRefused(t *testing.T) {
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/web": {Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"web","state":"exited"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(&DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"web","shell":"sh"}`)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != protocol.CodeDockerConflict {
		t.Fatalf("stopped = %d %s", rec.Code, rec.Body.String())
	}
	if client.minted() {
		t.Fatal("a stopped container received a ticket")
	}
}

func TestTerminalTicketNodeShapeIsGatedToo(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/other": {Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{"name":"other"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(policy, client)
	rec := doTicketAs(t, h, "admin", "/api/nodes/n1/v1/terminal/tickets", `{"target":"other"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("node shape = %d %s", rec.Code, rec.Body.String())
	}
	if client.minted() {
		t.Fatal("the node-shaped route bypassed the allowlist")
	}
}

func TestTerminalTicketResolvesIDToAllowlistedName(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web-*"}}
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/containers/abc123": {Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"name":"web-1","state":"running"}}`)},
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(policy, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"abc123","shell":"bash"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("resolved = %d %s", rec.Code, rec.Body.String())
	}
	got := client.paths()
	want := []string{"GET /v1/containers/abc123", "POST /v1/terminal/tickets"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("requests = %v", got)
	}
}

func TestTerminalTicketUnresolvableTargetIsRefused(t *testing.T) {
	policy := &DockerPolicy{Enabled: true, AllowedContainers: []string{"web"}}
	client := &ticketBFF{replies: map[string]bff.Response{
		"/v1/terminal/tickets": ticketMintReply(),
	}}
	h := newTicketPolicyHandler(policy, client)
	rec := doTicketAs(t, h, "admin", "/api/v1/terminal/tickets", `{"target":"ghost"}`)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "permission_denied" {
		t.Fatalf("unresolvable = %d %s", rec.Code, rec.Body.String())
	}
	if client.minted() {
		t.Fatal("an unresolvable container was minted a ticket")
	}
}
