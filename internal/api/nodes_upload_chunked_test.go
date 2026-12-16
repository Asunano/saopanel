package api

// P8 chunked upload at the BFF edge: metadata approval at init, a streamed
// chunk body, and no 4/64 MiB buffer anywhere on the data plane.

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

// streamUploadBFF reads the outbound body the way a transport would, which is
// the only way to prove the handler handed over r.Body instead of a buffer.
type streamUploadBFF struct {
	calls int
	addr  string
	req   bff.ProxyRequest
	body  []byte
	err   error
}

func (f *streamUploadBFF) Inventory(context.Context, string, string, string, string) (bff.Response, error) {
	return bff.Response{}, errNotImplemented
}

func (f *streamUploadBFF) Do(_ context.Context, addr string, pr bff.ProxyRequest) (bff.Response, error) {
	f.calls++
	f.addr = addr
	f.req = pr
	if pr.Body != nil {
		f.body, f.err = io.ReadAll(pr.Body)
	}
	return bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true}`),
		ContentType: "application/json; charset=utf-8",
	}, nil
}

const chunkedTestID = "0123456789abcdef0123456789abcdef"

func TestAgentUploadInitProxiesMetadataAndApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusCreated,
		Body:        []byte(`{"ok":true,"data":{"upload_id":"` + chunkedTestID + `"}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := `{"path":"/srv/www/app.tar","size":73400320}`

	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/files/uploads", body,
		map[string]string{
			"Idempotency-Key":  "upload-init-1",
			"If-None-Match":    "*",
			"Content-Type":     "application/json",
			"X-Approval-Token": "browser-supplied",
			"Cookie":           "saopanel_session=secret",
		})
	if rec.Code != http.StatusCreated || client.calls != 1 {
		t.Fatalf("status = %d calls = %d (%s)", rec.Code, client.calls, rec.Body)
	}
	if client.req.Method != http.MethodPost || client.req.Path != agentUploadsPath {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if string(client.req.BodyBytes) != body || client.req.Body != nil {
		t.Fatalf("init body = %q / reader %v", client.req.BodyBytes, client.req.Body)
	}
	if got := client.req.Header.Get("Idempotency-Key"); got != "upload-init-1" {
		t.Fatalf("idempotency key = %q", got)
	}
	checkWriteApproval(t, client, "files.upload")
	if rec.Body.String() != `{"ok":true,"data":{"upload_id":"`+chunkedTestID+`"}}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentUploadChunkStreamsBody(t *testing.T) {
	client := &streamUploadBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	body := strings.Repeat("c", 5<<20) // past the 4 MiB small-write reader

	rec := doAgentWrite(t, h, http.MethodPut,
		"/api/v1/files/uploads/"+chunkedTestID+"/chunks/7", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if client.calls != 1 || client.err != nil {
		t.Fatalf("calls = %d err = %v", client.calls, client.err)
	}
	if len(client.body) != len(body) {
		t.Fatalf("streamed %d bytes, want %d", len(client.body), len(body))
	}
	if client.req.Method != http.MethodPut ||
		client.req.Path != agentUploadsPath+"/"+chunkedTestID+"/chunks/7" {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Body == nil || client.req.BodyBytes != nil {
		t.Fatal("chunk was buffered; the data plane must stream r.Body")
	}
	if client.req.Approval != nil {
		t.Fatalf("chunk carried an approval: %+v", client.req.Approval)
	}
	if client.req.NodeID != "n1" {
		t.Fatalf("node id = %q", client.req.NodeID)
	}
}

func TestAgentUploadCompleteAndCancelSpendNoApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/nodes/n1/v1/files/uploads/"+chunkedTestID+"/complete", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	if client.req.Path != agentUploadsPath+"/"+chunkedTestID+"/complete" ||
		client.req.Method != http.MethodPost {
		t.Fatalf("complete request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("complete carried an approval: %+v", client.req.Approval)
	}

	rec = doAgentWrite(t, h, http.MethodDelete,
		"/api/v1/files/uploads/"+chunkedTestID, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", rec.Code, rec.Body)
	}
	if client.req.Path != agentUploadsPath+"/"+chunkedTestID ||
		client.req.Method != http.MethodDelete {
		t.Fatalf("cancel request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("cancel carried an approval: %+v", client.req.Approval)
	}
}

func TestAgentUploadRejectsBadRequestsLocally(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)

	cases := []struct {
		name, method, path string
		status             int
	}{
		{"collection GET", http.MethodGet, "/api/v1/files/uploads", http.StatusMethodNotAllowed},
		{"chunk POST", http.MethodPost,
			"/api/v1/files/uploads/" + chunkedTestID + "/chunks/0", http.StatusMethodNotAllowed},
		{"complete GET", http.MethodGet,
			"/api/v1/files/uploads/" + chunkedTestID + "/complete", http.StatusMethodNotAllowed},
		{"cancel POST", http.MethodPost,
			"/api/v1/files/uploads/" + chunkedTestID, http.StatusMethodNotAllowed},
		{"short id", http.MethodDelete, "/api/v1/files/uploads/abc", http.StatusNotFound},
		{"upper-case id", http.MethodDelete,
			"/api/v1/files/uploads/0123456789ABCDEF0123456789ABCDEF", http.StatusNotFound},
		{"bad index", http.MethodPut,
			"/api/v1/files/uploads/" + chunkedTestID + "/chunks/12x", http.StatusNotFound},
		{"negative index", http.MethodPut,
			"/api/v1/files/uploads/" + chunkedTestID + "/chunks/-1", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := doAgentWrite(t, h, tc.method, tc.path, "x", nil)
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.status, rec.Body)
			}
		})
	}
	if client.calls != 0 {
		t.Fatalf("a locally rejected request reached the agent: %d calls", client.calls)
	}
}

func TestAgentUploadChunkNoHomeNode(t *testing.T) {
	nodes := proxyNodes{inventoryTestNodes: newInventoryNode()}
	client := &streamUploadBFF{}
	h := newInventoryHandler(nodes, client)
	rec := doAgentWrite(t, h, http.MethodPut,
		"/api/v1/files/uploads/"+chunkedTestID+"/chunks/0", "x", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	if code := decodedErrorCode(t, rec); code != "node_required" {
		t.Fatalf("code = %q", code)
	}
	if client.calls != 0 {
		t.Fatalf("calls = %d", client.calls)
	}
}

// TestAgentUploadChunkRouteWinsOverReadCatchAll pins the mount order: the
// /files/* read proxy must not answer a chunk PUT with 405 before the upload
// route sees it.
func TestAgentUploadChunkRouteWinsOverReadCatchAll(t *testing.T) {
	client := &streamUploadBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWrite(t, h, http.MethodPut,
		"/api/nodes/n1/v1/files/uploads/"+chunkedTestID+"/chunks/0", "chunk", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if client.req.Path != agentUploadsPath+"/"+chunkedTestID+"/chunks/0" {
		t.Fatalf("path = %q", client.req.Path)
	}
}

// The fake must satisfy the router's interface, so a future change to
// InventoryBFF fails here before it fails in a handler.
var _ InventoryBFF = (*streamUploadBFF)(nil)
