package api

// P12-3 BFF tests: the import surface forwards only an import id, mints
// docker.backup on init and docker.backup.restore on restore, and never buffers
// a chunk body.

import (
	"io"
	"net/http"
	"testing"

	"saopanel/internal/bff"
)

const bffImportID = "0123456789abcdef0123456789abcdef"

func TestAgentBackupImportInit(t *testing.T) {
	const body = `{"filename":"demo.tar.gz","size":1024}`
	client := &proxyBFF{resp: bff.Response{
		Status: http.StatusCreated,
		Body: []byte(`{"ok":true,"data":{"import_id":"` + bffImportID +
			`","upload_url":"/v1/docker/backups/imports/` + bffImportID + `"}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/backups/imports", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if client.req.Method != http.MethodPost || client.req.Path != agentDockerBackupImports {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if string(client.req.BodyBytes) != body {
		t.Fatalf("body = %q", client.req.BodyBytes)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "docker.backup" || ap.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("approval = %+v", ap)
	}
}

func TestAgentBackupImportChunk(t *testing.T) {
	const chunk = "chunk-bytes"
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"upload_id":"` + bffImportID + `"}}`)}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPut,
		"/api/v1/docker/backups/imports/"+bffImportID+"/chunks/3", chunk)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	want := agentDockerBackupImports + "/" + bffImportID + "/chunks/3"
	if client.req.Method != http.MethodPut || client.req.Path != want {
		t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("chunk spent an approval: %+v", client.req.Approval)
	}
	if client.req.Body == nil {
		t.Fatal("chunk body was dropped")
	}
	body, _ := io.ReadAll(client.req.Body)
	if string(body) != chunk {
		t.Fatalf("chunk body = %q", body)
	}
}

func TestAgentBackupImportCompleteAndStatus(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{"import_id":"` + bffImportID + `"}}`)}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/backups/imports/"+bffImportID+"/complete", `{"password":"pw"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete = %d (%s)", rec.Code, rec.Body.String())
	}
	if client.req.Path != agentDockerBackupImports+"/"+bffImportID+"/complete" {
		t.Fatalf("complete path = %q", client.req.Path)
	}
	if client.req.Approval != nil {
		t.Fatalf("complete spent an approval")
	}
	rec = doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/docker/backups/imports/"+bffImportID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body.String())
	}
	if client.req.Path != agentDockerBackupImports+"/"+bffImportID {
		t.Fatalf("status path = %q", client.req.Path)
	}
}

func TestAgentBackupImportCancelAndRestore(t *testing.T) {
	client := &proxyBFF{resp: bff.Response{Status: http.StatusOK,
		Body: []byte(`{"ok":true,"data":{}}`)}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodDelete,
		"/api/v1/docker/backups/imports/"+bffImportID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel = %d (%s)", rec.Code, rec.Body.String())
	}
	if client.req.Approval != nil {
		t.Fatalf("cancel spent an approval")
	}
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/backups/imports/"+bffImportID+"/restore",
		`{"start":true,"project":"demo2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("restore = %d (%s)", rec.Code, rec.Body.String())
	}
	if client.req.Path != agentDockerBackupImports+"/"+bffImportID+"/restore" {
		t.Fatalf("restore path = %q", client.req.Path)
	}
	ap := client.req.Approval
	if ap == nil || ap.Tool != "docker.backup.restore" || ap.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("restore approval = %+v", ap)
	}
}

func TestAgentBackupImportRejectsBadShapes(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	for _, target := range []string{
		"/api/v1/docker/backups/imports/not-an-id",
		"/api/v1/docker/backups/importsXYZ",
		"/api/v1/docker/backups/imports/" + bffImportID + "/chunks/x",
		"/api/v1/docker/backups/imports/../complete",
		"/api/v1/docker/backups/imports/" + bffImportID + "/chunks/1/extra",
	} {
		rec := doProxy(t, h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s = %d (%s)", target, rec.Code, rec.Body.String())
		}
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d", client.calls)
	}
}

func TestAgentBackupImportAdminGate(t *testing.T) {
	client := &proxyBFF{}
	o := Options{Nodes: newProxyNodes(), BFF: client}
	rec := doAgentWrite(t, http.HandlerFunc(o.handleAgentDockerBackup),
		http.MethodPost, "/api/v1/docker/backups/imports",
		`{"filename":"x.tar.gz","size":1}`, nil)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("non-admin = %d %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d", client.calls)
	}
}
