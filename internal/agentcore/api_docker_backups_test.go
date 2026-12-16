package agentcore

// P12-1 route tests: export approval id, the synchronous answer, and the path
// grammar of the download. The fake backend records the project it was asked
// for, so a route that leaked a traversal would be visible before the
// filesystem is touched.

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type backupRouteManager struct {
	calls     []string
	requests  []protocol.DockerBackupExportRequest
	result    protocol.DockerBackupExportResult
	exportErr error
	archive   string
	pathErr   error
	pathName  string

	containerCalls    []string
	containerRequests []protocol.DockerBackupExportRequest
	containerResult   protocol.DockerBackupContainerExportResult
	containerErr      error
	containerArchive  string
	containerPathErr  error
}

func (f *backupRouteManager) Do(context.Context, protocol.DockerManageRequest) (any, error) {
	return nil, nil
}

func (f *backupRouteManager) ExportProjectBackup(_ context.Context, project string,
	req protocol.DockerBackupExportRequest) (protocol.DockerBackupExportResult, error) {
	f.calls = append(f.calls, project)
	f.requests = append(f.requests, req)
	if f.exportErr != nil {
		return protocol.DockerBackupExportResult{}, f.exportErr
	}
	return f.result, nil
}

func (f *backupRouteManager) ExportContainerBackup(_ context.Context, container string,
	req protocol.DockerBackupExportRequest) (protocol.DockerBackupContainerExportResult, error) {
	f.containerCalls = append(f.containerCalls, container)
	f.containerRequests = append(f.containerRequests, req)
	if f.containerErr != nil {
		return protocol.DockerBackupContainerExportResult{}, f.containerErr
	}
	return f.containerResult, nil
}

func (f *backupRouteManager) ContainerBackupArchivePath(container, name string) (string, error) {
	f.containerCalls = append(f.containerCalls, container+"/"+name)
	return f.containerArchive, f.containerPathErr
}

func (f *backupRouteManager) BackupArchivePath(project, name string) (string, error) {
	f.calls = append(f.calls, project+"/"+name)
	f.pathName = name
	return f.archive, f.pathErr
}

func newBackupRouteServer(t *testing.T, mgr dockerManager) *APIServer {
	t.Helper()
	s, _ := newTestAPIServer(t, APIOptions{})
	s.docker = mgr
	return s
}

func backupArchiveFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "20261212-101755.tar.gz")
	if err := os.WriteFile(path, []byte("bundle-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDockerBackupExportRoute(t *testing.T) {
	archive := backupArchiveFixture(t)
	mgr := &backupRouteManager{
		archive: archive,
		result: protocol.DockerBackupExportResult{
			Project: "demo", Name: "20261212-101755.tar.gz", Bytes: 12,
			SHA256: strings.Repeat("c", 64),
			Manifest: protocol.DockerBackupManifest{
				Format: protocol.DockerBackupFormatV1, Project: "demo",
				Services: []string{"web"},
			},
		},
	}
	s := newBackupRouteServer(t, mgr)
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathDockerBackupProjects+"/demo/export", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerBackupExportResult](t, envelopeOf(t, rec))
	if out.Name != "20261212-101755.tar.gz" || out.Manifest.Format != protocol.DockerBackupFormatV1 {
		t.Fatalf("result = %+v", out)
	}
	if len(mgr.calls) != 1 || mgr.calls[0] != "demo" {
		t.Fatalf("calls = %v", mgr.calls)
	}
	if toolRiskTable[apiToolDockerBackup] != apiApprovalRiskWrite {
		t.Fatalf("docker.backup risk = %q", toolRiskTable[apiToolDockerBackup])
	}
}

func TestDockerBackupExportDefaultsStopAndAcceptsPassword(t *testing.T) {
	// Absent body: stop defaults to true, so a plain export is consistent.
	mgr := &backupRouteManager{result: protocol.DockerBackupExportResult{
		Project: "demo", Name: "20261212-101755.tar.gz", Bytes: 12,
	}}
	s := newBackupRouteServer(t, mgr)
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathDockerBackupProjects+"/demo/export", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty body status = %d (%s)", rec.Code, rec.Body)
	}
	if len(mgr.requests) != 1 || !mgr.requests[0].ShouldStop() ||
		mgr.requests[0].Password != "" {
		t.Fatalf("default request = %+v", mgr.requests)
	}

	// Password + explicit stop=false reach the backend, but never the answer
	// or the agent log.
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	s, _ = newTestAPIServer(t, APIOptions{Logger: logger})
	mgr = &backupRouteManager{result: protocol.DockerBackupExportResult{
		Project: "demo", Name: "20261212-101755.tar.gz.enc", Bytes: 12,
		Encrypted: true,
	}}
	s.docker = mgr
	const password = "correct horse battery staple"
	rec = apiWriteBody(t, s, http.MethodPost,
		apiPathDockerBackupProjects+"/demo/export", apiTestToken,
		[]byte(`{"password":"`+password+`","stop":false}`),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if len(mgr.requests) != 1 || mgr.requests[0].Password != password ||
		mgr.requests[0].ShouldStop() {
		t.Fatalf("request = %+v", mgr.requests)
	}
	out := dataAs[protocol.DockerBackupExportResult](t, envelopeOf(t, rec))
	if !out.Encrypted || out.Name != "20261212-101755.tar.gz.enc" {
		t.Fatalf("result = %+v", out)
	}
	if strings.Contains(rec.Body.String(), password) {
		t.Fatal("password appears in the response")
	}
	if strings.Contains(logs.String(), password) {
		t.Fatal("password appears in the agent log")
	}
}

func TestDockerBackupExportRejectsBadBody(t *testing.T) {
	client := &backupRouteManager{}
	s := newBackupRouteServer(t, client)
	for _, body := range []string{
		`{"password":`,
		`{"password":"x","unknown":true}`,
		`{"password":"x"} trailing`,
	} {
		rec := apiWriteBody(t, s, http.MethodPost,
			apiPathDockerBackupProjects+"/demo/export", apiTestToken,
			[]byte(body), map[string]string{"Content-Type": "application/json"})
		wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
	}
	if len(client.calls) != 0 {
		t.Fatalf("bad bodies reached the backend: %v", client.calls)
	}
}

func TestDockerBackupEncryptedDownloadContentType(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "20261212-101755.tar.gz.enc")
	if err := os.WriteFile(path, []byte("sealed-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &backupRouteManager{archive: path}
	s := newBackupRouteServer(t, mgr)
	target := apiPathDockerBackupProjects + "/demo/archives/20261212-101755.tar.gz.enc/download"
	rec := apiDo(t, s, http.MethodGet, target, apiTestToken, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "sealed-bytes" {
		t.Fatalf("status = %d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != dockerBackupEncryptedContentType {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "20261212-101755.tar.gz.enc") {
		t.Fatalf("Content-Disposition = %q", got)
	}
}

func TestDockerBackupExportErrors(t *testing.T) {
	mgr := &backupRouteManager{exportErr: dockerctl.Coded(
		protocol.CodeDockerBackupInvalid, "bad project")}
	s := newBackupRouteServer(t, mgr)
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathDockerBackupProjects+"/demo/export", apiTestToken, nil, nil)
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerBackupInvalid)

	// GET on the export path is a method error, not a read.
	rec = apiDo(t, s, http.MethodGet, apiPathDockerBackupProjects+"/demo/export", apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET export status = %d", rec.Code)
	}
	// A server without a backend answers 503 before approval.
	noBackend := newBackupRouteServer(t, nil)
	rec = apiWriteBody(t, noBackend, http.MethodPost,
		apiPathDockerBackupProjects+"/demo/export", apiTestToken, nil, nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no backend status = %d", rec.Code)
	}
}

func TestDockerBackupDownloadRoute(t *testing.T) {
	archive := backupArchiveFixture(t)
	mgr := &backupRouteManager{archive: archive}
	s := newBackupRouteServer(t, mgr)
	target := apiPathDockerBackupProjects + "/demo/archives/20261212-101755.tar.gz/download"
	rec := apiDo(t, s, http.MethodGet, target, apiTestToken, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	if rec.Body.String() != "bundle-bytes" {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != dockerBackupContentType {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, "20261212-101755.tar.gz") {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if mgr.pathName != "20261212-101755.tar.gz" {
		t.Fatalf("path name = %q", mgr.pathName)
	}
	// HEAD and Range are ServeContent's, not a second implementation.
	rec = apiDo(t, s, http.MethodHead, target, apiTestToken, "")
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("HEAD = %d body=%q", rec.Code, rec.Body.String())
	}
	rec = p4aDockerExportGet(t, s, http.MethodGet, target, map[string]string{"Range": "bytes=0-5"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "bundle" {
		t.Fatalf("range = %d %q", rec.Code, rec.Body.String())
	}
}

func TestDockerBackupRouteRejectsTraversal(t *testing.T) {
	s := newBackupRouteServer(t, &backupRouteManager{archive: backupArchiveFixture(t)})
	for _, target := range []string{
		apiPathDockerBackupProjects + "/../export",
		apiPathDockerBackupProjects + "/%2e%2e/export",
		apiPathDockerBackupProjects + "/demo/archives/../download",
		apiPathDockerBackupProjects + "/demo/archives/a%2Fb.tar.gz/download",
		apiPathDockerBackupProjects + "/demo/archives/evil.txt/download",
		apiPathDockerBackupProjects + "/demo/archives//download",
		apiPathDockerBackupProjects + "/demo/archives/x.tar.gz/download/extra",
	} {
		rec := apiDo(t, s, http.MethodGet, target, apiTestToken, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d (%s)", target, rec.Code, rec.Body)
		}
	}
}

func TestDockerBackupDownloadMissing(t *testing.T) {
	mgr := &backupRouteManager{pathErr: dockerctl.Coded(
		protocol.CodeDockerBackupNotFound, "missing")}
	s := newBackupRouteServer(t, mgr)
	rec := apiDo(t, s, http.MethodGet,
		apiPathDockerBackupProjects+"/demo/archives/20261212-101755.tar.gz/download",
		apiTestToken, "")
	wantAPIError(t, rec, http.StatusNotFound, protocol.CodeDockerBackupNotFound)

	// A non-regular file is a conflict, not a read of something else.
	dir := t.TempDir()
	mgr.pathErr = nil
	mgr.archive = dir
	rec = apiDo(t, s, http.MethodGet,
		apiPathDockerBackupProjects+"/demo/archives/20261212-101755.tar.gz/download",
		apiTestToken, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("directory status = %d", rec.Code)
	}
}

func TestDockerContainerBackupExportRoute(t *testing.T) {
	mgr := &backupRouteManager{containerResult: protocol.DockerBackupContainerExportResult{
		Container: "webapp", Name: "20261212-120000.tar.gz", Bytes: 42,
		SHA256: strings.Repeat("d", 64),
		Manifest: protocol.DockerBackupManifest{
			Format: protocol.DockerBackupFormatV1, Kind: "container",
			Project: "webapp", ContainerName: "webapp",
			Source: protocol.DockerBackupSource{Arch: "amd64"},
		},
	}}
	s := newBackupRouteServer(t, mgr)
	rec := apiWriteBody(t, s, http.MethodPost,
		apiPathDockerBackupContainers+"/webapp/export", apiTestToken,
		[]byte(`{"password":"p","stop":false}`),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerBackupContainerExportResult](t, envelopeOf(t, rec))
	if out.Container != "webapp" || out.Manifest.Kind != "container" ||
		out.Manifest.ContainerName != "webapp" {
		t.Fatalf("result = %+v", out)
	}
	if len(mgr.containerCalls) != 1 || mgr.containerCalls[0] != "webapp" ||
		len(mgr.containerRequests) != 1 || mgr.containerRequests[0].Password != "p" ||
		mgr.containerRequests[0].ShouldStop() {
		t.Fatalf("backend request = %v %+v", mgr.containerCalls, mgr.containerRequests)
	}
	if toolRiskTable[apiToolDockerBackup] != apiApprovalRiskWrite {
		t.Fatalf("docker.backup risk = %q", toolRiskTable[apiToolDockerBackup])
	}
}

func TestDockerContainerBackupRoutesRejectBadShapes(t *testing.T) {
	mgr := &backupRouteManager{}
	s := newBackupRouteServer(t, mgr)
	for _, item := range []struct{ method, target string }{
		{http.MethodPost, apiPathDockerBackupContainers + "/../export"},
		{http.MethodPost, apiPathDockerBackupContainers + "/web%2Fapp/export"},
		{http.MethodPost, apiPathDockerBackupContainers + "/webapp/export/extra"},
		{http.MethodGet, apiPathDockerBackupContainers + "/webapp/archives/not-a-backup/download"},
	} {
		rec := apiDo(t, s, item.method, item.target, apiTestToken, "")
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s status = %d", item.method, item.target, rec.Code)
		}
	}
	if len(mgr.containerCalls) != 0 {
		t.Fatalf("bad shapes reached the backend: %v", mgr.containerCalls)
	}
}

func TestDockerContainerBackupDownload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "20261212-120000.tar.gz.enc")
	if err := os.WriteFile(path, []byte("container-bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	mgr := &backupRouteManager{containerArchive: path}
	s := newBackupRouteServer(t, mgr)
	target := apiPathDockerBackupContainers +
		"/webapp/archives/20261212-120000.tar.gz.enc/download"
	rec := apiDo(t, s, http.MethodGet, target, apiTestToken, "")
	if rec.Code != http.StatusOK || rec.Body.String() != "container-bundle" {
		t.Fatalf("status = %d body=%q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Type"); got != dockerBackupEncryptedContentType {
		t.Fatalf("Content-Type = %q", got)
	}
	if len(mgr.containerCalls) != 1 ||
		mgr.containerCalls[0] != "webapp/20261212-120000.tar.gz.enc" {
		t.Fatalf("calls = %v", mgr.containerCalls)
	}
}
