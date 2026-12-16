package api

// The image upload surface shares the chunked transport with files.upload:
// init mints docker.image.upload, chunks stream r.Body, and complete/cancel
// spend no approval.

import (
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/bff"
	"saopanel/pkg/protocol"
)

func TestAgentImageUploadInitMintsImageApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusCreated,
		Body:        []byte(`{"ok":true,"data":{"upload_id":"` + chunkedTestID + `","kind":"build"}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	body := `{"kind":"build","filename":"context.tar.gz","size":73400320}`

	rec := doAgentWrite(t, h, http.MethodPost, "/api/v1/images/uploads", body,
		map[string]string{"Idempotency-Key": "image-init-1"})
	if rec.Code != http.StatusCreated || client.calls != 1 {
		t.Fatalf("status = %d calls = %d (%s)", rec.Code, client.calls, rec.Body)
	}
	if client.req.Method != http.MethodPost || client.req.Path != agentImageUploadsPath {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if string(client.req.BodyBytes) != body || client.req.Body != nil {
		t.Fatalf("init body=%q reader=%v", client.req.BodyBytes, client.req.Body)
	}
	checkWriteApproval(t, client, "docker.image.upload")
}

func TestAgentImageUploadChunkStreamsPastSmallWriteBound(t *testing.T) {
	client := &streamUploadBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	body := strings.Repeat("g", 5<<20)

	rec := doAgentWrite(t, h, http.MethodPut,
		"/api/v1/images/uploads/"+chunkedTestID+"/chunks/2", body, nil)
	if rec.Code != http.StatusOK || client.err != nil {
		t.Fatalf("status = %d err = %v (%s)", rec.Code, client.err, rec.Body)
	}
	if len(client.body) != len(body) {
		t.Fatalf("streamed %d bytes, want %d", len(client.body), len(body))
	}
	if client.req.Path != agentImageUploadsPath+"/"+chunkedTestID+"/chunks/2" {
		t.Fatalf("path = %q", client.req.Path)
	}
	if client.req.Body == nil || client.req.BodyBytes != nil {
		t.Fatal("chunk was buffered; the image data plane must stream")
	}
	if client.req.Approval != nil {
		t.Fatalf("chunk carried an approval: %+v", client.req.Approval)
	}
}

func TestAgentImageUploadCompleteAndCancelMintNoApproval(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK, Body: []byte(`{"ok":true}`)}}
	h := newInventoryHandler(newProxyNodes(), client)

	rec := doAgentWrite(t, h, http.MethodPost,
		"/api/nodes/n1/v1/images/uploads/"+chunkedTestID+"/complete", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	if client.req.Path != agentImageUploadsPath+"/"+chunkedTestID+"/complete" {
		t.Fatalf("complete path = %q", client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("complete carried an approval: %+v", client.req.Approval)
	}

	rec = doAgentWrite(t, h, http.MethodDelete,
		"/api/v1/images/uploads/"+chunkedTestID, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", rec.Code, rec.Body)
	}
	if client.req.Path != agentImageUploadsPath+"/"+chunkedTestID ||
		client.req.Method != http.MethodDelete {
		t.Fatalf("cancel request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("cancel carried an approval: %+v", client.req.Approval)
	}
}

func TestAgentImageUploadRejectsBadShapesLocally(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK}}
	h := newInventoryHandler(newProxyNodes(), client)
	cases := []struct {
		name, method, path string
		status             int
	}{
		{"collection GET", http.MethodGet, "/api/v1/images/uploads", http.StatusMethodNotAllowed},
		{"chunk POST", http.MethodPost,
			"/api/v1/images/uploads/" + chunkedTestID + "/chunks/0", http.StatusMethodNotAllowed},
		{"complete PUT", http.MethodPut,
			"/api/v1/images/uploads/" + chunkedTestID + "/complete", http.StatusMethodNotAllowed},
		{"cancel POST", http.MethodPost,
			"/api/v1/images/uploads/" + chunkedTestID, http.StatusMethodNotAllowed},
		{"bad id", http.MethodDelete, "/api/v1/images/uploads/not-an-id", http.StatusNotFound},
		{"bad index", http.MethodPut,
			"/api/v1/images/uploads/" + chunkedTestID + "/chunks/1x", http.StatusNotFound},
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

// TestAgentImageUploadNeedsDockerEnabled keeps a disabled panel from staging
// image archives on a node it does not manage; the file surface is untouched.
func TestAgentImageUploadNeedsDockerEnabled(t *testing.T) {
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/v1/images/uploads",
			`{"kind":"build","filename":"context.tar.gz","size":1024}`},
		{http.MethodPut, "/api/v1/images/uploads/" + chunkedTestID + "/chunks/0", "x"},
		{http.MethodPost, "/api/v1/images/uploads/" + chunkedTestID + "/complete", ""},
		{http.MethodDelete, "/api/v1/images/uploads/" + chunkedTestID, ""},
	} {
		client := &proxyBFF{}
		h := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
		rec := doDockerRole(t, h, "admin", tc.method, tc.path, tc.body)
		if rec.Code != http.StatusServiceUnavailable ||
			dockerErrorCode(t, rec) != protocol.CodeDockerDisabled || client.calls != 0 {
			t.Fatalf("%s %s: status=%d calls=%d (%s)", tc.method, tc.path, rec.Code,
				client.calls, rec.Body)
		}
	}
	client := &proxyBFF{resp: bff.Response{Status: http.StatusCreated,
		Body: []byte(`{"ok":true,"data":{"upload_id":"` + chunkedTestID + `"}}`)}}
	h := newDockerPolicyHandler(&DockerPolicy{Enabled: false}, client)
	rec := doDockerRole(t, h, "admin", http.MethodPost, "/api/v1/files/uploads", `{"path":"/srv/app"}`)
	if rec.Code != http.StatusCreated || client.calls != 1 {
		t.Fatalf("file upload while Docker is off: status=%d calls=%d (%s)", rec.Code,
			client.calls, rec.Body)
	}
}
