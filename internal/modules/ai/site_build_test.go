package ai

// P9-6 "帮我建站" end to end: a fake model drives the real loop and the real
// executable skill tools against an HTTP server that implements the agent's site
// routes. The mutation asserted at the end is a site row the API actually wrote,
// so the test proves the assistant changed the site API — not merely that a
// prompt mentioned it.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"saopanel/internal/ai/agentlink"
	aiexec "saopanel/internal/ai/exec"
	"saopanel/internal/ai/loop"
	"saopanel/internal/ai/provider"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/invoke"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/core/sse"
)

// fakeSiteAPI is a miniature agent: it stores what POST /v1/sites writes.
type fakeSiteAPI struct {
	mu       sync.Mutex
	previews int
	sites    map[string]map[string]any
	certs    []string
	srv      *httptest.Server
}

func newFakeSiteAPI(t *testing.T) *fakeSiteAPI {
	t.Helper()
	api := &fakeSiteAPI{sites: map[string]map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sites/preview", func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		api.previews++
		api.mu.Unlock()
		writeAgent(w, http.StatusOK, map[string]any{"conf": "server { listen 80; server_name shop.example.com; }"})
	})
	mux.HandleFunc("POST /v1/sites", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id, _ := body["id"].(string)
		if id == "" {
			id = "shop"
		}
		body["id"] = id
		body["version"] = 1
		api.mu.Lock()
		api.sites[id] = body
		api.mu.Unlock()
		writeAgent(w, http.StatusCreated, body)
	})
	mux.HandleFunc("POST /v1/sites/{id}/certificates", func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		api.certs = append(api.certs, r.PathValue("id"))
		api.mu.Unlock()
		writeAgent(w, http.StatusOK, map[string]any{"id": r.PathValue("id"), "issued": true})
	})
	api.srv = httptest.NewServer(mux)
	t.Cleanup(api.srv.Close)
	return api
}

func writeAgent(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "data": data})
}

// httpLink is the test's implementation of the panel -> node door: a real HTTP
// request to the fake agent, with the approval header the BFF would sign.
type httpLink struct{ base string }

func (l httpLink) Do(ctx context.Context, _ string, req agentlink.Request) (agentlink.Response, error) {
	var body io.Reader
	if len(req.BodyBytes) > 0 {
		body = bytes.NewReader(req.BodyBytes)
	}
	url := l.base + req.Path
	if req.Query != "" {
		url += "?" + req.Query
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, url, body)
	if err != nil {
		return agentlink.Response{}, err
	}
	if len(req.BodyBytes) > 0 {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if req.Approval != nil {
		httpReq.Header.Set("X-Approval-Token", "test:"+req.Approval.Tool)
	}
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return agentlink.Response{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return agentlink.Response{Status: resp.StatusCode, Body: raw}, nil
}

// skillRun records executable tool outcomes for the assertion.
type skillRun struct {
	mu    sync.Mutex
	ok    map[string]bool
	fails map[string]string
}

func (s *skillRun) RecordTool(_ context.Context, _, tool string, ok bool, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ok == nil {
		s.ok, s.fails = map[string]bool{}, map[string]string{}
	}
	s.ok[tool] = ok
	if !ok {
		s.fails[tool] = msg
	}
}

// siteFlow is the wiring a flow test needs: the real module, loop and tools,
// plus the fake agent the tools call over HTTP.
type siteFlow struct {
	m   *Module
	srv *httptest.Server
}

func newSiteFlow(t *testing.T, api *fakeSiteAPI, model *fakeModel, rec aiexec.Recorder) *siteFlow {
	t.Helper()
	dir := t.TempDir()
	db, w := openHarnessStore(t, dir)
	reg := registry.New()
	runner := aiexec.New(aiexec.Options{Link: httpLink{base: api.srv.URL}, Recorder: rec})
	if err := aiexec.Register(reg, runner.Tools()); err != nil {
		t.Fatalf("register exec tools: %v", err)
	}
	appr, err := approval.New(approval.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatal(err)
	}
	prov, err := provider.New(provider.Options{DB: db.SQL(), Writer: w,
		KeyPath: filepath.Join(dir, "ai", "master.key")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.Save(context.Background(), provider.Save{
		Kind: provider.KindOpenAI, BaseURL: model.URL + "/v1", Model: "fake", Key: testKey,
	}); err != nil {
		t.Fatal(err)
	}
	pol := policy.New(policy.Options{})
	lp, err := loop.New(loop.Options{Providers: prov, Registry: reg, Policy: pol,
		Invoker: invoke.NewDispatcher(reg, discardLog(), appr, pol), Approvals: appr,
		Logger: discardLog(), Limits: loop.DefaultLimits()})
	if err != nil {
		t.Fatal(err)
	}
	m := New(Deps{Providers: prov, Policy: pol, Streams: sse.NewHub(),
		Logger: discardLog(), Loop: lp})
	return &siteFlow{m: m, srv: newServerFor(t, m)}
}

// approveNext answers the approval card in an SSE answer and returns the next
// card's tool name plus its id.
func approveNext(t *testing.T, f *siteFlow, body string) (string, string) {
	t.Helper()
	var pending struct {
		ApprovalID string `json:"approval_id"`
		Tool       string `json:"tool"`
	}
	decodeInto(t, find(t, events(t, body), "approval_required"), &pending)
	return pending.ApprovalID, pending.Tool
}

func TestBuildSiteFlowMutatesTheSiteAPI(t *testing.T) {
	api := newFakeSiteAPI(t)
	rec := &skillRun{}
	model := newModel(t,
		toolCall("c1", "site.preview", `{"id":"shop","domains":["shop.example.com"],"runtime":"php","php_version":"8.2"}`),
		toolCall("c2", "site.create", `{"id":"shop","domains":["shop.example.com"],"runtime":"php","php_version":"8.2","root":"/opt/saopanel/www/shop"}`),
		toolCall("c3", "site.cert.issue", `{"id":"shop","email":"ops@example.com"}`),
		text("站点 shop.example.com 已创建并申请证书。"),
	)
	f := newSiteFlow(t, api, model, rec)

	// Turn one: preview runs, create suspends for approval.
	_, body := postTo(t, f.srv, "/chat", `{"message":"帮我建个 PHP 站点 shop.example.com"}`)
	approvalID, tool := approveNext(t, f, body)
	if tool != "site.create" {
		t.Fatalf("approval asked for %q, want site.create", tool)
	}
	// The preview wrote nothing; the create is still only proposed.
	api.mu.Lock()
	if len(api.sites) != 0 || api.previews != 1 {
		api.mu.Unlock()
		t.Fatalf("preview wrote a site or did not run: sites=%v previews=%d", api.sites, api.previews)
	}
	api.mu.Unlock()

	// Approve the create; the model then asks for the certificate.
	_, body = postTo(t, f.srv, "/approve", `{"approval_id":"`+approvalID+`","decision":"approve"}`)
	approvalID, tool = approveNext(t, f, body)
	if tool != "site.cert.issue" {
		t.Fatalf("second approval asked for %q, want site.cert.issue", tool)
	}
	api.mu.Lock()
	created := api.sites["shop"]
	api.mu.Unlock()
	if created["runtime"] != "php" || created["php_version"] != "8.2" {
		t.Fatalf("site row = %v", created)
	}

	// Approve the certificate; the turn finishes with the model's text.
	_, body = postTo(t, f.srv, "/approve", `{"approval_id":"`+approvalID+`","decision":"approve"}`)
	find(t, events(t, body), "done")
	api.mu.Lock()
	certs := append([]string{}, api.certs...)
	api.mu.Unlock()
	if len(certs) != 1 || certs[0] != "shop" {
		t.Fatalf("certificate calls = %v", certs)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	for _, name := range []string{"site.preview", "site.create", "site.cert.issue"} {
		if ok, seen := rec.ok[name]; !seen || !ok {
			t.Fatalf("%s outcome = %v (%s)", name, ok, rec.fails[name])
		}
	}
}

// TestBuildSiteFlowDeniedApprovalDoesNotMutate pins the "do not bypass
// approvals" rule: a denied create must leave the site API untouched.
func TestBuildSiteFlowDeniedApprovalDoesNotMutate(t *testing.T) {
	api := newFakeSiteAPI(t)
	model := newModel(t,
		toolCall("c1", "site.create", `{"id":"denied","domains":["denied.example.com"],"runtime":"static"}`),
		text("已取消。"),
	)
	f := newSiteFlow(t, api, model, nil)
	_, body := postTo(t, f.srv, "/chat", `{"message":"建站 denied.example.com"}`)
	approvalID, _ := approveNext(t, f, body)
	postTo(t, f.srv, "/approve", `{"approval_id":"`+approvalID+`","decision":"deny"}`)
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.sites) != 0 {
		t.Fatalf("a denied approval created a site: %v", api.sites)
	}
}

func discardLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
