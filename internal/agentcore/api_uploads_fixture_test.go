package agentcore

// Shared fixture of the chunked-upload tests: a data root, a node database and
// the API server that has both wired.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
)

// uploadFixture is a data root, a node database and the API server that has
// both wired, which is exactly what enables the chunked surface.
type uploadFixture struct {
	root  string
	s     *APIServer
	db    *store.DB
	clock *apiTestClock
}

func newUploadFixture(t *testing.T) *uploadFixture {
	t.Helper()
	return newUploadFixtureWith(t, false)
}

// newUploadFixtureWith lets the P9 full-root attachment tests build the same
// server with the administrator's full-disk policy, which is what a deployed
// agent always runs (cmd/agent sets FullRoot).
func newUploadFixtureWith(t *testing.T, fullRoot bool) *uploadFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("eval tempdir: %v", err)
	}
	writeFixture(t, filepath.Join(root, "www", "index.html"), "<h1>hi</h1>", 0o644)
	writeFixture(t, filepath.Join(root, "www", "site", "app.js"), "console.log(1)", 0o644)
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatalf("node db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	clock := &apiTestClock{at: apiTestNow}
	a := &Agent{opts: Options{Version: "0.2.0", Root: root}, id: "n_test", name: "test-host"}
	s, err := NewAPIServer(a, APIOptions{
		TokenFile:       writeTokenFile(t, apiTestToken, 0o600),
		Now:             clock.Now,
		Logger:          discardLogger(),
		DB:              db,
		FullRoot:        fullRoot,
		DisableApproval: true,
	})
	if err != nil {
		t.Fatalf("NewAPIServer: %v", err)
	}
	if s.uploads == nil {
		t.Fatal("chunked upload is not wired")
	}
	return &uploadFixture{root: root, s: s, db: db, clock: clock}
}

func (fx *uploadFixture) stagingDir() string {
	return filepath.Join(fx.root, "state", "uploads")
}

func (fx *uploadFixture) initUpload(t *testing.T, req agentapi.UploadInitRequest,
	headers map[string]string) (agentapi.UploadInitResult, *httptest.ResponseRecorder) {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathFilesUploads, apiTestToken,
		jsonBytes(t, req), headers)
	if rec.Code != http.StatusCreated {
		return agentapi.UploadInitResult{}, rec
	}
	return dataAs[agentapi.UploadInitResult](t, envelopeOf(t, rec)), rec
}

func (fx *uploadFixture) chunk(t *testing.T, id string, index int, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	path := apiPathFilesUploads + "/" + id + "/chunks/" + strconv.Itoa(index)
	return apiWriteBody(t, fx.s, http.MethodPut, path, apiTestToken, body, nil)
}

func (fx *uploadFixture) complete(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, fx.s, http.MethodPost,
		apiPathFilesUploads+"/"+id+"/complete", apiTestToken, nil, nil)
}

func (fx *uploadFixture) cancel(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, fx.s, http.MethodDelete,
		apiPathFilesUploads+"/"+id, apiTestToken, nil, nil)
}

// assertCommitted proves a successful complete left the done row for the
// replay window and removed the staging file.
func (fx *uploadFixture) assertCommitted(t *testing.T, id string) {
	t.Helper()
	assertUploadSessionDone(t, fx.db, fx.s.uploads, id)
}

// assertUploadSessionDone is shared with the approval fixture, whose server is
// built from the same pieces but a different struct.
func assertUploadSessionDone(t *testing.T, db *store.DB, m *uploadManager, id string) {
	t.Helper()
	var state string
	if err := db.SQL().QueryRow(`SELECT state FROM upload_sessions WHERE id = ?`, id).Scan(&state); err != nil {
		t.Fatalf("read session state: %v", err)
	}
	if state != string(uploadrepo.StateDone) {
		t.Fatalf("session %s state = %q, want done", id, state)
	}
	if temp, ok := m.tempFor(id); ok {
		if _, err := os.Lstat(temp); !os.IsNotExist(err) {
			t.Fatalf("staging file for %s survived the commit", id)
		}
	}
}

// assertClean proves a session left neither a row nor a staging file.
func (fx *uploadFixture) assertClean(t *testing.T) {
	t.Helper()
	var rows int
	if err := fx.db.SQL().QueryRow(`SELECT COUNT(1) FROM upload_sessions`).Scan(&rows); err != nil {
		t.Fatalf("count upload_sessions: %v", err)
	}
	if rows != 0 {
		t.Fatalf("upload_sessions rows = %d, want 0", rows)
	}
	entries, err := os.ReadDir(fx.stagingDir())
	if err != nil {
		t.Fatalf("read staging dir: %v", err)
	}
	for _, entry := range entries {
		t.Errorf("staging file left behind: %s", entry.Name())
	}
}

// uploadTestData is deterministic non-zero bytes, so a short write or an
// all-zero hole changes the hash.
func uploadTestData(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte((i*31 + 7) & 0xff)
	}
	return data
}

func fileHash(t *testing.T, path string) string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(h.Sum(nil))
}
