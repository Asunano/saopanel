package api

// P12-1 BFF tests: the export mints docker.backup (write) and the download
// streams the agent's gzip bytes. Path traversal and malformed shapes are
// rejected before a BFF call, so no approval is minted for them.

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"saopanel/internal/bff"
)

func TestAgentDockerBackupExport(t *testing.T) {
	const body = `{}`
	for _, path := range []string{
		"/api/v1/docker/backups/projects/demo/export",
		"/api/nodes/n1/v1/docker/backups/projects/demo/export",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"project":"demo","name":"20261212-101755.tar.gz","bytes":12,"manifest":{"format":"saopanel-docker-backup/v1","project":"demo"}}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != agentDockerBackupProjects+"/demo/export" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if string(client.req.BodyBytes) != body {
				t.Fatalf("body = %q", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.backup" || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
			if client.req.Timeout < agentDockerBackupExportTimeout {
				t.Fatalf("timeout = %s", client.req.Timeout)
			}
		})
	}
}

func TestAgentDockerBackupExportGates(t *testing.T) {
	client := &proxyBFF{}
	o := Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Nodes: newProxyNodes(), BFF: client}
	rec := doAgentWrite(t, http.HandlerFunc(o.handleAgentDockerBackup),
		http.MethodPost, "/api/v1/docker/backups/projects/demo/export", `{}`, nil)
	if rec.Code != http.StatusForbidden || decodedErrorCode(t, rec) != "admin_required" {
		t.Fatalf("non-admin = %d %q", rec.Code, decodedErrorCode(t, rec))
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d", client.calls)
	}
	// No home node: /api/v1 cannot pick a Docker daemon.
	h := newInventoryHandler(proxyNodes{inventoryTestNodes: newInventoryNode()}, &proxyBFF{})
	rec = doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/backups/projects/demo/export", `{}`)
	if rec.Code != http.StatusConflict || decodedErrorCode(t, rec) != "node_required" {
		t.Fatalf("no home = %d %q", rec.Code, decodedErrorCode(t, rec))
	}
}

func TestAgentDockerBackupDownload(t *testing.T) {
	const name = "20261212-101755.tar.gz"
	const body = "bundle-gzip-bytes"
	header := http.Header{
		"Content-Type":        {"application/gzip"},
		"Content-Disposition": {`attachment; filename="` + name + `"`},
		"Accept-Ranges":       {"bytes"},
		"Content-Length":      {strconv.Itoa(len(body))},
		"Set-Cookie":          {"agent_session=secret"},
	}
	client := &streamBFF{resp: &http.Response{
		StatusCode: http.StatusOK, Header: header,
		Body: io.NopCloser(strings.NewReader(body)),
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/docker/backups/projects/demo/archives/"+name+"/download?inline=1",
		map[string]string{"Range": "bytes=0-5"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if client.calls != 1 || client.req.Approval != nil {
		t.Fatalf("calls=%d approval=%+v", client.calls, client.req.Approval)
	}
	want := agentDockerBackupProjects + "/demo/archives/" + name + "/download"
	if client.req.Path != want {
		t.Fatalf("path = %q, want %q", client.req.Path, want)
	}
	if client.req.RawQuery != "inline=1" {
		t.Fatalf("query = %q", client.req.RawQuery)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/gzip" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Set-Cookie"); got != "" {
		t.Fatalf("agent Set-Cookie leaked: %q", got)
	}
	if rec.Body.String() != body {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestAgentDockerBackupExportForwardsPasswordAndStop(t *testing.T) {
	const body = `{"password":"s3cret","stop":false}`
	client := &proxyBFF{resp: bff.Response{
		Status:      http.StatusOK,
		Body:        []byte(`{"ok":true,"data":{"project":"demo","name":"20261212-101755.tar.gz.enc","bytes":12,"encrypted":true,"manifest":{"format":"saopanel-docker-backup/v1","project":"demo"}}}`),
		ContentType: "application/json; charset=utf-8",
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doAgentWriteAs(t, h, "alice", http.MethodPost,
		"/api/v1/docker/backups/projects/demo/export", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if string(client.req.BodyBytes) != body {
		t.Fatalf("body = %q", client.req.BodyBytes)
	}
	if client.req.Approval == nil || client.req.Approval.Tool != "docker.backup" ||
		client.req.Approval.Risk != bff.ApprovalRiskWrite {
		t.Fatalf("approval = %+v", client.req.Approval)
	}
	if strings.Contains(rec.Body.String(), "s3cret") {
		t.Fatal("BFF response leaked the password")
	}
}

func TestAgentDockerBackupEncryptedDownload(t *testing.T) {
	const name = "20261212-101755.tar.gz.enc"
	const body = "sealed-bytes"
	header := http.Header{
		"Content-Type":        {"application/octet-stream"},
		"Content-Disposition": {`attachment; filename="` + name + `"`},
		"Content-Length":      {strconv.Itoa(len(body))},
	}
	client := &streamBFF{resp: &http.Response{
		StatusCode: http.StatusOK, Header: header,
		Body: io.NopCloser(strings.NewReader(body)),
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/v1/docker/backups/projects/demo/archives/"+name+"/download", nil)
	if rec.Code != http.StatusOK || rec.Body.String() != body {
		t.Fatalf("status = %d body=%q", rec.Code, rec.Body.String())
	}
	if client.req.Path != agentDockerBackupProjects+"/demo/archives/"+name+"/download" {
		t.Fatalf("path = %q", client.req.Path)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/octet-stream" {
		t.Fatalf("Content-Type = %q", got)
	}
}

func TestAgentDockerBackupRouteRejectsTraversal(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	for _, target := range []string{
		"/api/v1/docker/backups/projects/../export",
		"/api/v1/docker/backups/projects/%2e%2e/export",
		"/api/v1/docker/backups/projects/demo/archives/../download",
		"/api/v1/docker/backups/projects/demo/archives/a%2Fb.tar.gz/download",
		"/api/v1/docker/backups/projects/demo/archives/evil.txt/download",
		"/api/v1/docker/backups/projects/demo/archives//download",
		"/api/v1/docker/backups/projects/demo/archives/x.tar.gz/download/extra",
		"/api/v1/docker/backups/projects/demo/archives/x.tar.gz.enc.tar.gz/download",
		"/api/v1/docker/backups/projects/demo/archives/x.tar.gz.enc.enc/download",
	} {
		rec := doProxy(t, h, http.MethodGet, target, nil)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s = %d (%s)", target, rec.Code, rec.Body.String())
		}
	}
	if client.calls != 0 {
		t.Fatalf("bff calls = %d, want 0", client.calls)
	}
}

func TestAgentDockerBackupWrongMethod(t *testing.T) {
	h := newInventoryHandler(newProxyNodes(), &proxyBFF{})
	rec := doProxy(t, h, http.MethodGet, "/api/v1/docker/backups/projects/demo/export", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET export = %d", rec.Code)
	}
	rec = doProxy(t, h, http.MethodPost,
		"/api/v1/docker/backups/projects/demo/archives/20261212-101755.tar.gz/download", nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST download = %d", rec.Code)
	}
}

func TestAgentDockerContainerBackupExport(t *testing.T) {
	const body = `{"password":"p","stop":true}`
	for _, path := range []string{
		"/api/v1/docker/backups/containers/webapp/export",
		"/api/nodes/n1/v1/docker/backups/containers/webapp/export",
	} {
		t.Run(path, func(t *testing.T) {
			client := &proxyBFF{resp: bff.Response{
				Status:      http.StatusOK,
				Body:        []byte(`{"ok":true,"data":{"container":"webapp","name":"20261212-120000.tar.gz","bytes":12,"manifest":{"format":"saopanel-docker-backup/v1","kind":"container","project":"webapp","container_name":"webapp"}}}`),
				ContentType: "application/json; charset=utf-8",
			}}
			h := newInventoryHandler(newProxyNodes(), client)
			rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			if client.req.Method != http.MethodPost ||
				client.req.Path != agentDockerBackupContainers+"/webapp/export" {
				t.Fatalf("request = %s %s", client.req.Method, client.req.Path)
			}
			if string(client.req.BodyBytes) != body {
				t.Fatalf("body = %q", client.req.BodyBytes)
			}
			ap := client.req.Approval
			if ap == nil || ap.Tool != "docker.backup" || ap.Risk != bff.ApprovalRiskWrite ||
				ap.NodeID != "n1" || ap.Actor != "alice" {
				t.Fatalf("approval = %+v", ap)
			}
		})
	}
}

func TestAgentDockerContainerBackupDownload(t *testing.T) {
	const name = "20261212-120000.tar.gz"
	const body = "container-gzip-bytes"
	client := &streamBFF{resp: &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type":        {"application/gzip"},
			"Content-Disposition": {`attachment; filename="` + name + `"`},
			"Content-Length":      {strconv.Itoa(len(body))},
		},
		Body: io.NopCloser(strings.NewReader(body)),
	}}
	h := newInventoryHandler(newProxyNodes(), client)
	rec := doProxy(t, h, http.MethodGet,
		"/api/nodes/n1/v1/docker/backups/containers/webapp/archives/"+name+"/download",
		nil)
	if rec.Code != http.StatusOK || rec.Body.String() != body {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := agentDockerBackupContainers + "/webapp/archives/" + name + "/download"
	if client.calls != 1 || client.req.Path != want || client.req.Approval != nil {
		t.Fatalf("calls=%d path=%q approval=%+v", client.calls, client.req.Path, client.req.Approval)
	}
}

func TestAgentDockerContainerBackupRejectsBadNames(t *testing.T) {
	client := &proxyBFF{}
	h := newInventoryHandler(newProxyNodes(), client)
	for _, path := range []string{
		"/api/v1/docker/backups/containers/-bad/export",
		"/api/v1/docker/backups/containers/web%2Fapp/export",
		"/api/v1/docker/backups/containers/webapp/archives/x.tar.gz.enc.enc/download",
	} {
		rec := doAgentWriteAs(t, h, "alice", http.MethodPost, path, `{}`)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d", path, rec.Code)
		}
	}
	if client.calls != 0 {
		t.Fatalf("invalid names reached the BFF: %d", client.calls)
	}
}
