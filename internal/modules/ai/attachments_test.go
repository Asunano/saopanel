package ai

// P9-6 panel-side attachment tests: the HTTP lifecycle (init → chunk → complete →
// list → delete), the chat-side pinning rules, and the TTL sweep. A fake link
// stands in for the node; the store, the audit trail and the handlers are real.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/ai/attachments"
	aihist "saopanel/internal/ai/history"
	"saopanel/internal/core/nodehub"
)

type linkCall struct {
	method, path, query string
	approval            *agentlink.Approval
	body                string
}

type fakeAttachLink struct {
	mu    sync.Mutex
	calls []linkCall
}

func (f *fakeAttachLink) Do(_ context.Context, _ string, req agentlink.Request) (agentlink.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, linkCall{method: req.Method, path: req.Path, query: req.Query,
		approval: req.Approval, body: string(req.BodyBytes)})
	f.mu.Unlock()
	switch {
	case req.Method == http.MethodPost && req.Path == "/v1/ai/attachments":
		return agentlink.Response{Status: http.StatusCreated,
			Body: []byte(`{"ok":true,"data":{"attachment_id":"att_0123456789abcdef",
				"upload_id":"` + strings.Repeat("a", 32) + `",
				"path":"/opt/saopanel/state/ai/attachments/x/original.bin",
				"chunk_size":8388608,"chunks":1}}`)}, nil
	case req.Method == http.MethodPut && strings.Contains(req.Path, "/chunks/"):
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"received_bytes":4,"chunks_received":1,"complete":true}}`)}, nil
	case req.Method == http.MethodPost && strings.HasSuffix(req.Path, "/complete"):
		return agentlink.Response{Status: http.StatusOK,
			Body: []byte(`{"ok":true,"data":{"path":"/opt/saopanel/state/ai/attachments/x/original.bin",
				"bytes":4,"sha256":"` + strings.Repeat("b", 64) + `"}}`)}, nil
	default:
		return agentlink.Response{Status: http.StatusOK, Body: []byte(`{"ok":true,"data":{}}`)}, nil
	}
}

func (f *fakeAttachLink) last() linkCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[len(f.calls)-1]
}

func (f *fakeAttachLink) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type fakeNodes struct{ list []nodehub.NodeView }

func (f fakeNodes) List() []nodehub.NodeView { return f.list }

// newAttachModule builds a module with the history database (and therefore the
// attachment store), a fake node roster and a fake link.
func newAttachModule(t *testing.T) (*Module, *fakeAttachLink) {
	t.Helper()
	db, w := openHarnessStore(t, t.TempDir())
	hist, err := aihist.New(aihist.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatal(err)
	}
	link := &fakeAttachLink{}
	m := New(Deps{History: hist, Link: link, Nodes: fakeNodes{list: []nodehub.NodeView{
		{ID: "n_home", Home: true, Status: "online"},
		{ID: "n_other", Status: "online"},
	}}})
	m.initStores()
	return m, link
}

// doHTTP runs one request against the module's mux.
func doHTTP(t *testing.T, m *Module, method, path, body string) (int, string) {
	t.Helper()
	srv := httptest.NewServer(m.HTTP())
	defer srv.Close()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw := make([]byte, 0, 1024)
	buf := make([]byte, 1024)
	for {
		n, err := resp.Body.Read(buf)
		raw = append(raw, buf[:n]...)
		if err != nil {
			break
		}
	}
	return resp.StatusCode, string(raw)
}

func TestAttachmentHTTPLifecycle(t *testing.T) {
	m, link := newAttachModule(t)
	status, body := doHTTP(t, m, http.MethodPost, "/attachments",
		`{"session_id":"sess_0123456789abcdef","node_id":"n_home","filename":"site.tar.gz","mime":"application/gzip","size":4}`)
	if status != http.StatusCreated {
		t.Fatalf("init = %d %s", status, body)
	}
	if !strings.Contains(body, `"upload_id":"`+strings.Repeat("a", 32)) {
		t.Fatalf("init body = %s", body)
	}
	var initAnswer struct {
		Attachment attachments.Attachment `json:"attachment"`
	}
	if err := json.Unmarshal([]byte(body), &initAnswer); err != nil || initAnswer.Attachment.ID == "" {
		t.Fatalf("init answer = %s (%v)", body, err)
	}
	id := initAnswer.Attachment.ID
	init := link.last()
	if init.approval == nil || init.approval.Tool != "ai.attachment.upload" {
		t.Fatalf("init approval = %+v", init.approval)
	}
	if !strings.Contains(init.body, `"session_id":"sess_0123456789abcdef"`) {
		t.Fatalf("node init body = %s", init.body)
	}

	uploadAndComplete(t, m, link, id)

	status, body = doHTTP(t, m, http.MethodGet, "/conversations/sess_0123456789abcdef/attachments", "")
	if status != http.StatusOK || !strings.Contains(body, id) {
		t.Fatalf("list = %d %s", status, body)
	}

	status, body = doHTTP(t, m, http.MethodDelete, "/attachments/"+id, "")
	if status != http.StatusNoContent {
		t.Fatalf("delete = %d %s", status, body)
	}
	call := link.last()
	if call.method != http.MethodDelete || !strings.HasPrefix(call.path, "/v1/ai/attachments/sess_0123456789abcdef/") {
		t.Fatalf("delete call = %+v", call)
	}
	if call.approval == nil || call.approval.Tool != "ai.attachment.delete" {
		t.Fatalf("delete approval = %+v", call.approval)
	}
	if _, err := m.attach.Get(context.Background(), id); err != attachments.ErrNotFound {
		t.Fatalf("row after delete = %v", err)
	}
}

// uploadAndComplete drives one file through the chunked session and asserts the
// node saw the existing upload routes, not an attachment-specific chunk route.
func uploadAndComplete(t *testing.T, m *Module, link *fakeAttachLink, id string) {
	t.Helper()
	status, body := doHTTP(t, m, http.MethodPut, "/attachments/"+id+"/chunks/0", "data")
	if status != http.StatusOK {
		t.Fatalf("chunk = %d %s", status, body)
	}
	if got := link.last(); got.path != "/v1/files/uploads/"+strings.Repeat("a", 32)+"/chunks/0" {
		t.Fatalf("chunk path = %s", got.path)
	}
	status, body = doHTTP(t, m, http.MethodPost, "/attachments/"+id+"/complete", "")
	if status != http.StatusOK {
		t.Fatalf("complete = %d %s", status, body)
	}
	if !strings.Contains(body, `"status":"ready"`) ||
		!strings.Contains(body, `"sha256":"`+strings.Repeat("b", 64)) {
		t.Fatalf("complete body = %s", body)
	}
	// A complete whose 200 was lost is retried; the ready row is the answer.
	status, body = doHTTP(t, m, http.MethodPost, "/attachments/"+id+"/complete", "")
	if status != http.StatusOK || !strings.Contains(body, `"status":"ready"`) {
		t.Fatalf("retried complete = %d %s", status, body)
	}
}

func TestAttachmentInitWithoutNodesAnswers503(t *testing.T) {
	m, _ := newAttachModule(t)
	m.deps.Link = nil
	status, body := doHTTP(t, m, http.MethodPost, "/attachments",
		`{"filename":"a","size":1}`)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "agent_link_unavailable") {
		t.Fatalf("init without link = %d %s", status, body)
	}
}

func TestResolveTurnAttachmentsEnforcesPinAndSession(t *testing.T) {
	m, _ := newAttachModule(t)
	ctx := context.Background()
	ready := attachments.Attachment{
		ID: "att_ready", SessionID: "sess_0123456789abcdef", NodeID: "n_other",
		Filename: "a", Size: 1, StoragePath: "/opt/saopanel/state/ai/a/original.bin",
		Status: attachments.StatusReady, ExpiresAt: time.Now().Add(time.Hour).UnixMilli(),
	}
	if err := m.attach.Create(ctx, ready); err != nil {
		t.Fatal(err)
	}
	if err := m.attach.Complete(ctx, ready.ID, 4, strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if _, _, ok := m.resolveTurnAttachments(rec, httptest.NewRequest(http.MethodPost, "/chat", nil),
		"sess_0123456789abcdef", "n_home", []string{"att_ready"}); ok {
		t.Fatal("attachment on another node was accepted")
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "attachment_node_mismatch") {
		t.Fatalf("wrong-node answer = %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	got, session, ok := m.resolveTurnAttachments(rec, httptest.NewRequest(http.MethodPost, "/chat", nil),
		"sess_0123456789abcdef", "n_other", []string{"att_ready", "att_ready"})
	if !ok || len(got) != 1 || session != "sess_0123456789abcdef" {
		t.Fatalf("resolve = %+v %q %v (%s)", got, session, ok, rec.Body)
	}
	if got[0].Path != ready.StoragePath || got[0].Node != "n_other" {
		t.Fatalf("turn attachment = %+v", got[0])
	}
	// An attachment from another conversation is refused.
	rec = httptest.NewRecorder()
	if _, _, ok := m.resolveTurnAttachments(rec, httptest.NewRequest(http.MethodPost, "/chat", nil),
		"sess_other", "n_other", []string{"att_ready"}); ok {
		t.Fatal("foreign-session attachment was accepted")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("foreign session answer = %d", rec.Code)
	}
}

func TestExpiredAttachmentSweepDeletesRowAndNodeDirectory(t *testing.T) {
	m, link := newAttachModule(t)
	ctx := context.Background()
	expired := attachments.Attachment{
		ID: "att_expired", SessionID: "sess_0123456789abcdef", NodeID: "n_home",
		Filename: "old", Size: 1, Status: attachments.StatusReady,
		StoragePath: "/opt/saopanel/state/ai/a/original.bin",
		ExpiresAt:   time.Now().Add(-time.Hour).UnixMilli(),
	}
	if err := m.attach.Create(ctx, expired); err != nil {
		t.Fatal(err)
	}
	m.sweepExpiredAttachments()
	if _, err := m.attach.Get(ctx, expired.ID); err != attachments.ErrNotFound {
		t.Fatalf("expired row = %v", err)
	}
	found := false
	for _, c := range link.calls {
		if c.method == http.MethodDelete && strings.HasPrefix(c.path, "/v1/ai/attachments/") {
			found = true
			if c.approval == nil || c.approval.Tool != "ai.attachment.delete" {
				t.Fatalf("sweep approval = %+v", c.approval)
			}
		}
	}
	if !found {
		t.Fatalf("sweep made no attachment delete call: %+v", link.calls)
	}
}

func TestConversationDeleteRemovesAttachments(t *testing.T) {
	m, link := newAttachModule(t)
	ctx := context.Background()
	row := attachments.Attachment{
		ID: "att_conv", SessionID: "sess_0123456789abcdef", NodeID: "n_home",
		Filename: "a", Size: 1, Status: attachments.StatusReady,
		StoragePath: "/opt/saopanel/state/ai/a/original.bin",
	}
	if err := m.attach.Create(ctx, row); err != nil {
		t.Fatal(err)
	}
	if removed := m.deleteSessionAttachments(ctx, row.SessionID); removed != 1 {
		t.Fatalf("removed = %d", removed)
	}
	if _, err := m.attach.Get(ctx, row.ID); err != attachments.ErrNotFound {
		t.Fatalf("row after conversation delete = %v", err)
	}
	if got := link.last(); !strings.HasPrefix(got.path, "/v1/ai/attachments/") {
		t.Fatalf("conversation delete call = %+v", got)
	}
}
