package agentcore

// P12-3 route tests. The fake backend records exactly what the HTTP layer
// passed it: an import id, a chunk index, a password and the restore options.
// A route that invented a path would be visible here before a filesystem is
// touched.

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

type fakeBackupImporter struct {
	createReq      agentapi.DockerBackupImportInitRequest
	createErr      error
	chunkID        string
	chunkIndex     int
	chunkBytes     string
	completeID     string
	completeSecret string
	statusID       string
	cancelID       string
	restoreID      string
	restoreOpt     protocol.DockerBackupRestoreRequest
	restoreResult  protocol.DockerBackupRestoreResult
	restoreErr     error
}

func (f *fakeBackupImporter) Do(context.Context, protocol.DockerManageRequest) (any, error) {
	return nil, nil
}

func (f *fakeBackupImporter) BackupImportCreate(_ context.Context,
	req agentapi.DockerBackupImportInitRequest) (agentapi.DockerBackupImportInitResult, error) {
	f.createReq = req
	if f.createErr != nil {
		return agentapi.DockerBackupImportInitResult{}, f.createErr
	}
	return agentapi.DockerBackupImportInitResult{
		ImportID: importTestID, UploadURL: apiPathDockerBackupImports + "/" + importTestID,
		Filename: req.Filename, Size: req.Size, ChunkSize: 8 << 20, Chunks: 1,
	}, nil
}

func (f *fakeBackupImporter) BackupImportChunk(_ context.Context, id string, index int,
	body io.Reader) (agentapi.UploadChunkResult, error) {
	f.chunkID = id
	f.chunkIndex = index
	buffer := make([]byte, 64)
	n, _ := body.Read(buffer)
	f.chunkBytes = string(buffer[:n])
	return agentapi.UploadChunkResult{UploadID: id, Index: index,
		ReceivedBytes: int64(n), ChunksReceived: 1, Chunks: 1, Complete: true}, nil
}

func (f *fakeBackupImporter) BackupImportComplete(_ context.Context, id,
	password string) (protocol.DockerBackupImportStatus, error) {
	f.completeID = id
	f.completeSecret = password
	return protocol.DockerBackupImportStatus{ImportID: id,
		State: protocol.DockerBackupImportReady}, nil
}

func (f *fakeBackupImporter) BackupImportStatus(_ context.Context,
	id string) (protocol.DockerBackupImportStatus, error) {
	f.statusID = id
	return protocol.DockerBackupImportStatus{ImportID: id,
		State: protocol.DockerBackupImportOpen}, nil
}

func (f *fakeBackupImporter) BackupImportCancel(_ context.Context,
	id string) (agentapi.UploadCancelResult, error) {
	f.cancelID = id
	return agentapi.UploadCancelResult{UploadID: id, Cancelled: true}, nil
}

func (f *fakeBackupImporter) BackupImportRestore(_ context.Context, id string,
	req protocol.DockerBackupRestoreRequest) (protocol.DockerBackupRestoreResult, error) {
	f.restoreID = id
	f.restoreOpt = req
	return f.restoreResult, f.restoreErr
}

const importTestID = "0123456789abcdef0123456789abcdef"

func newImportServer(t *testing.T) (*APIServer, *fakeBackupImporter) {
	t.Helper()
	backend := &fakeBackupImporter{}
	return newBackupRouteServer(t, backend), backend
}

func TestBackupImportInitRoute(t *testing.T) {
	server, backend := newImportServer(t)
	rec := apiWriteJSON(t, server, apiPathDockerBackupImports, map[string]any{
		"filename": "demo-backup-20261212-101755.tar.gz", "size": 1024,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.DockerBackupImportInitResult](t, envelopeOf(t, rec))
	if out.ImportID != importTestID || out.UploadURL != apiPathDockerBackupImports+"/"+importTestID {
		t.Fatalf("result = %+v", out)
	}
	if backend.createReq.Filename != "demo-backup-20261212-101755.tar.gz" ||
		backend.createReq.Size != 1024 {
		t.Fatalf("request = %+v", backend.createReq)
	}
	if rec.Header().Get("Location") == "" {
		t.Fatal("no Location header")
	}
}

func TestBackupImportInitFieldErrors(t *testing.T) {
	server, backend := newImportServer(t)
	backend.createErr = errBackupImportName
	rec := apiWriteJSON(t, server, apiPathDockerBackupImports, map[string]any{
		"filename": "../escape.tar.gz", "size": 1,
	})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
	rec = apiWriteBody(t, server, http.MethodGet, apiPathDockerBackupImports,
		apiTestToken, nil, nil)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET init = %d", rec.Code)
	}
}

func TestBackupImportChunkAndComplete(t *testing.T) {
	server, backend := newImportServer(t)
	rec := apiWriteBody(t, server, http.MethodPut,
		apiPathDockerBackupImports+"/"+importTestID+"/chunks/0", apiTestToken,
		[]byte("chunk-bytes"), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("chunk status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.chunkID != importTestID || backend.chunkIndex != 0 ||
		backend.chunkBytes != "chunk-bytes" {
		t.Fatalf("chunk = %q %d %q", backend.chunkID, backend.chunkIndex, backend.chunkBytes)
	}
	rec = apiWriteJSON(t, server,
		apiPathDockerBackupImports+"/"+importTestID+"/complete",
		map[string]any{"password": "secret"})
	if rec.Code != http.StatusOK {
		t.Fatalf("complete status = %d (%s)", rec.Code, rec.Body)
	}
	if backend.completeID != importTestID || backend.completeSecret != "secret" {
		t.Fatalf("complete = %q %q", backend.completeID, backend.completeSecret)
	}
	// An empty complete body is valid (a plain bundle needs no password).
	rec = apiWriteBody(t, server, http.MethodPost,
		apiPathDockerBackupImports+"/"+importTestID+"/complete", apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty complete = %d (%s)", rec.Code, rec.Body)
	}
}

func TestBackupImportStatusAndCancel(t *testing.T) {
	server, backend := newImportServer(t)
	rec := apiDo(t, server, http.MethodGet, apiPathDockerBackupImports+"/"+importTestID,
		apiTestToken, "")
	if rec.Code != http.StatusOK || backend.statusID != importTestID {
		t.Fatalf("status = %d id=%q", rec.Code, backend.statusID)
	}
	rec = apiDo(t, server, http.MethodDelete, apiPathDockerBackupImports+"/"+importTestID,
		apiTestToken, "")
	if rec.Code != http.StatusOK || backend.cancelID != importTestID {
		t.Fatalf("cancel = %d id=%q", rec.Code, backend.cancelID)
	}
	rec = apiDo(t, server, http.MethodPost, apiPathDockerBackupImports+"/"+importTestID,
		apiTestToken, "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST session = %d", rec.Code)
	}
}

func TestBackupImportRestoreRoute(t *testing.T) {
	server, backend := newImportServer(t)
	backend.restoreResult = protocol.DockerBackupRestoreResult{
		ImportID: importTestID, Project: "demo2", ProjectDir: "/x/demo2", Started: true,
	}
	rec := apiWriteJSON(t, server,
		apiPathDockerBackupImports+"/"+importTestID+"/restore",
		map[string]any{"project": "demo2", "start": true, "volume_policy": "skip"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[protocol.DockerBackupRestoreResult](t, envelopeOf(t, rec))
	if out.Project != "demo2" || !out.Started {
		t.Fatalf("result = %+v", out)
	}
	if backend.restoreOpt.Project != "demo2" || !backend.restoreOpt.Start ||
		backend.restoreOpt.VolumePolicy != "skip" {
		t.Fatalf("options = %+v", backend.restoreOpt)
	}
	if toolRiskTable[apiToolDockerBackupRestore] != apiApprovalRiskWrite {
		t.Fatalf("restore risk = %q", toolRiskTable[apiToolDockerBackupRestore])
	}
}

func TestBackupImportRestoreConflictDetails(t *testing.T) {
	server, backend := newImportServer(t)
	backend.restoreErr = dockerctl.Coded(protocol.CodeDockerBackupConflict, "冲突")
	backend.restoreResult = protocol.DockerBackupRestoreResult{
		Conflicts: []protocol.DockerBackupConflict{
			{Kind: "volume", Name: "demo_dbdata", Detail: "卷已存在"},
		},
	}
	rec := apiWriteJSON(t, server,
		apiPathDockerBackupImports+"/"+importTestID+"/restore", map[string]any{})
	wantAPIError(t, rec, http.StatusConflict, protocol.CodeDockerBackupConflict)
	env := envelopeOf(t, rec)
	details, _ := env.Error.Details["conflicts"]
	if details == nil {
		t.Fatalf("conflict details missing: %+v", env.Error)
	}
}

func TestBackupImportBackendMissing(t *testing.T) {
	server := newBackupRouteServer(t, nil)
	rec := apiWriteBody(t, server, http.MethodPost, apiPathDockerBackupImports,
		apiTestToken, []byte(`{"filename":"x.tar.gz","size":1}`), nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", rec.Code)
	}
}

// TestBackupImportRestoreOptionsRoute proves the additive restore options reach
// the backend unchanged: the decoder is strict, so the DTO and the route must
// agree on every field name, and an unknown field must still be a 422.
func TestBackupImportRestoreOptionsRoute(t *testing.T) {
	server, backend := newImportServer(t)
	rec := apiWriteJSON(t, server,
		apiPathDockerBackupImports+"/"+importTestID+"/restore", map[string]any{
			"start":            true,
			"port_overrides":   []any{map[string]any{"service": "web", "old": "8090", "new": "18090"}},
			"uid":              1000,
			"gid":              1001,
			"bind_ownership":   []any{map[string]any{"name": "./data", "uid": 2000}},
			"volume_ownership": []any{map[string]any{"name": "demo_dbdata", "gid": 3000}},
		})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
	}
	opt := backend.restoreOpt
	if !opt.Start || len(opt.PortOverrides) != 1 ||
		opt.PortOverrides[0].Service != "web" || opt.PortOverrides[0].New != "18090" {
		t.Fatalf("port overrides = %+v", opt.PortOverrides)
	}
	if opt.UID == nil || *opt.UID != 1000 || opt.GID == nil || *opt.GID != 1001 {
		t.Fatalf("global ownership = %+v", opt)
	}
	if len(opt.BindOwnership) != 1 || opt.BindOwnership[0].Name != "./data" ||
		opt.BindOwnership[0].UID == nil || *opt.BindOwnership[0].UID != 2000 ||
		opt.BindOwnership[0].GID != nil {
		t.Fatalf("bind ownership = %+v", opt.BindOwnership)
	}
	if len(opt.VolumeOwnership) != 1 || opt.VolumeOwnership[0].GID == nil ||
		*opt.VolumeOwnership[0].GID != 3000 || opt.VolumeOwnership[0].UID != nil {
		t.Fatalf("volume ownership = %+v", opt.VolumeOwnership)
	}
	rec = apiWriteJSON(t, server,
		apiPathDockerBackupImports+"/"+importTestID+"/restore",
		map[string]any{"port_override": "typo"})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

// managerBackupImporter answers init from a real session manager, so the route
// test below exercises the manager's own validation instead of a canned error.
type managerBackupImporter struct {
	fakeBackupImporter
	manager *backupImportManager
}

func (f *managerBackupImporter) BackupImportCreate(_ context.Context,
	req agentapi.DockerBackupImportInitRequest) (agentapi.DockerBackupImportInitResult, error) {
	return f.manager.Create(req)
}

// TestBackupImportInitMalformedSHA: a digest that is not 64 hex characters is a
// request error, so the route answers 422 — not the 502 an uncoded failure maps
// to.
func TestBackupImportInitMalformedSHA(t *testing.T) {
	manager := newBackupImportManager(filepath.Join(t.TempDir(), "imports"),
		func(context.Context, string, string, string) (dockerbackup.Bundle, error) {
			return dockerbackup.Bundle{}, nil
		}, dockerbackup.DefaultLimits())
	server := newBackupRouteServer(t, &managerBackupImporter{manager: manager})
	rec := apiWriteJSON(t, server, apiPathDockerBackupImports, map[string]any{
		"filename": "demo-backup-20261212-101755.tar.gz", "size": 1024, "sha256": "zz",
	})
	wantAPIError(t, rec, http.StatusUnprocessableEntity, protocol.CodeDockerRequestInvalid)
}

// TestBackupRestorerWiresRollbackCallbacks: the restorer this node builds
// carries both rollback halves, and they address exactly this node's compose
// manager: ComposeDown takes down containers and networks without -v, Forget
// drops the directory mapping.
func TestBackupRestorerWiresRollbackCallbacks(t *testing.T) {
	m, calls := newTestCompose(t)
	saveForActions(t, m)
	restorer, err := (&agentDocker{client: m.client, compose: m}).backupRestorer()
	if err != nil {
		t.Fatal(err)
	}
	if restorer.Forget == nil || restorer.ComposeDown == nil {
		t.Fatal("a rollback callback is not wired")
	}
	dir, _, err := m.projectDir(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	if err := restorer.ComposeDown(context.Background(), dir, "shop"); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " down --remove-orphans") ||
		strings.Contains((*calls)[0], "--volumes") {
		t.Fatalf("down argv = %v", *calls)
	}
	if err := restorer.Forget(context.Background(), "shop"); err != nil {
		t.Fatal(err)
	}
}
