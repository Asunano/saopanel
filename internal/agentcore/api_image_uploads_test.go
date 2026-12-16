package agentcore

// Image archive upload tests: the browser pushes a build context or load
// archive past the old 64 MiB synchronous bound straight into the agent's
// inbox, and build/load refuse every path outside it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"saopanel/internal/core/uploadrepo"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

func (fx *uploadFixture) imageInbox() string {
	return filepath.Join(fx.root, "state", "images", "inbox")
}

func (fx *uploadFixture) initImageUpload(t *testing.T, req agentapi.ImageUploadInitRequest) (agentapi.ImageUploadInitResult, *httptest.ResponseRecorder) {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathImagesUploads, apiTestToken,
		jsonBytes(t, req), nil)
	if rec.Code != http.StatusCreated {
		return agentapi.ImageUploadInitResult{}, rec
	}
	return dataAs[agentapi.ImageUploadInitResult](t, envelopeOf(t, rec)), rec
}

func (fx *uploadFixture) imageChunk(t *testing.T, id string, index int, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	path := apiPathImagesUploads + "/" + id + "/chunks/" + strconv.Itoa(index)
	return apiWriteBody(t, fx.s, http.MethodPut, path, apiTestToken, body, nil)
}

func (fx *uploadFixture) imageComplete(t *testing.T, id string) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, fx.s, http.MethodPost,
		apiPathImagesUploads+"/"+id+"/complete", apiTestToken, nil, nil)
}

// uploadAllImageChunks sends every index and checks the committed prefix after
// each one, including the partial last chunk.
func uploadAllImageChunks(t *testing.T, fx *uploadFixture, res agentapi.ImageUploadInitResult, data []byte) {
	t.Helper()
	for i := 0; i < res.Chunks; i++ {
		start := i * int(res.ChunkSize)
		end := start + int(res.ChunkSize)
		if end > len(data) {
			end = len(data)
		}
		chunk := fx.imageChunk(t, res.UploadID, i, data[start:end])
		if chunk.Code != http.StatusOK {
			t.Fatalf("chunk %d: %d (%s)", i, chunk.Code, chunk.Body)
		}
		got := dataAs[agentapi.UploadChunkResult](t, envelopeOf(t, chunk))
		if got.ReceivedBytes != int64(end) || got.ChunksReceived != i+1 {
			t.Fatalf("chunk %d = %+v", i, got)
		}
		if got.Complete != (i == res.Chunks-1) {
			t.Fatalf("chunk %d complete = %v", i, got.Complete)
		}
	}
}

func TestImageUploadChunkedCommit70MiB(t *testing.T) {
	fx := newUploadFixture(t)
	data := uploadTestData(70 << 20)
	sum := sha256.Sum256(data)

	res, rec := fx.initImageUpload(t, agentapi.ImageUploadInitRequest{
		Kind: "build", Filename: "context.tar.gz",
		Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: status = %d (%s)", rec.Code, rec.Body)
	}
	if res.UploadID == "" || res.Kind != "build" || res.Filename != "context.tar.gz" {
		t.Fatalf("init = %+v", res)
	}
	if res.ChunkSize != imageUploadChunkSize || res.Chunks != 9 {
		t.Fatalf("chunk size/chunks = %d/%d", res.ChunkSize, res.Chunks)
	}
	uploadAllImageChunks(t, fx, res, data)
	rec = fx.imageComplete(t, res.UploadID)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.ImageUploadResult](t, envelopeOf(t, rec))
	if out.Kind != "build" || out.Size != int64(len(data)) || out.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("complete = %+v", out)
	}
	if !filepath.IsAbs(out.Path) || filepath.Dir(out.Path) != fx.imageInbox() {
		t.Fatalf("path = %q, want a direct child of %q", out.Path, fx.imageInbox())
	}
	info, err := os.Stat(out.Path)
	if err != nil || info.Size() != int64(len(data)) {
		t.Fatalf("stat inbox file: %v (size %v)", err, info)
	}
	if got := fileHash(t, out.Path); got != out.SHA256 {
		t.Fatalf("inbox hash = %s, want %s", got, out.SHA256)
	}
	// A completed transfer leaves no staging file behind.
	entries, err := os.ReadDir(fx.imageInbox())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".part" || entry.Name()[0] == '.' {
			t.Fatalf("staging file survived: %s", entry.Name())
		}
	}
	// The returned path is exactly what the build manager accepts.
	mgr := fx.s.docker.(*agentDocker)
	if _, err := mgr.images.inboxFile(out.Path); err != nil {
		t.Fatalf("build guard rejected the committed path: %v", err)
	}
}

func TestImageUploadInitValidation(t *testing.T) {
	fx := newUploadFixture(t)
	cases := []struct {
		name  string
		req   agentapi.ImageUploadInitRequest
		field string
	}{
		{"invalid kind", agentapi.ImageUploadInitRequest{
			Kind: "compose", Filename: "x.tar", Size: 1,
		}, "kind"},
		{"build needs tar.gz", agentapi.ImageUploadInitRequest{
			Kind: "build", Filename: "context.zip", Size: 1,
		}, "filename"},
		{"path traversal filename", agentapi.ImageUploadInitRequest{
			Kind: "load", Filename: "../x.tar", Size: 1,
		}, "filename"},
		{"empty archive", agentapi.ImageUploadInitRequest{
			Kind: "load", Filename: "x.tar", Size: 0,
		}, "size"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathImagesUploads, apiTestToken,
				jsonBytes(t, tc.req), nil)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			env := envelopeOf(t, rec)
			if env.Error == nil || env.Error.Code != "args_invalid" {
				t.Fatalf("error = %+v", env.Error)
			}
			if env.Error.Details["field"] != tc.field {
				t.Fatalf("field = %v, want %q", env.Error.Details["field"], tc.field)
			}
		})
	}
}

func TestImageBuildAndLoadRejectOutsidePaths(t *testing.T) {
	fx := newUploadFixture(t)
	mgr := fx.s.docker.(*agentDocker)
	if err := os.MkdirAll(fx.imageInbox(), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(fx.root, "www", "outside.tar.gz")
	if err := os.WriteFile(outside, []byte("tar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.builds.Start(outside, "app:1.0", "Dockerfile"); dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("build outside path = %v", err)
	}
	if _, err := mgr.images.Load(context.Background(), outside); dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("load outside path = %v", err)
	}
	inside := filepath.Join(fx.imageInbox(), "ctx.tar.gz")
	if err := os.WriteFile(inside, []byte("tar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.builds.Start(inside, "app", "Dockerfile"); dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("build without a tag = %v", err)
	}
	staging := filepath.Join(fx.imageInbox(), ".hidden.part")
	if err := os.WriteFile(staging, []byte("tar"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.images.Load(context.Background(), staging); dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("load staging path = %v", err)
	}
}

func TestImageUploadCancelRemovesStagingBytes(t *testing.T) {
	fx := newUploadFixture(t)
	res, rec := fx.initImageUpload(t, agentapi.ImageUploadInitRequest{
		Kind: "load", Filename: "image.tar", Size: 10,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("init: %d (%s)", rec.Code, rec.Body)
	}
	if chunk := fx.imageChunk(t, res.UploadID, 0, []byte("0123456789")); chunk.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", chunk.Code, chunk.Body)
	}
	cancel := apiWriteBody(t, fx.s, http.MethodDelete,
		apiPathImagesUploads+"/"+res.UploadID, apiTestToken, nil, nil)
	if cancel.Code != http.StatusOK {
		t.Fatalf("cancel: %d (%s)", cancel.Code, cancel.Body)
	}
	out := dataAs[agentapi.UploadCancelResult](t, envelopeOf(t, cancel))
	if !out.Cancelled || out.BytesRemoved != 10 {
		t.Fatalf("cancel = %+v", out)
	}
	if chunk := fx.imageChunk(t, res.UploadID, 0, []byte("0123456789")); chunk.Code != http.StatusNotFound {
		t.Fatalf("chunk after cancel = %d (%s)", chunk.Code, chunk.Body)
	}
	entries, err := os.ReadDir(fx.imageInbox())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("cancel left %d file(s) in the inbox", len(entries))
	}
}

func TestImageUploadQuotaAndExpiry(t *testing.T) {
	fx := newUploadFixture(t)
	up := fx.s.docker.(*agentDocker).images.uploads
	var first string
	for i := 0; i < imageUploadMaxSessions; i++ {
		res, rec := fx.initImageUpload(t, agentapi.ImageUploadInitRequest{
			Kind: "load", Filename: "image.tar", Size: 1,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("init %d: %d (%s)", i, rec.Code, rec.Body)
		}
		if i == 0 {
			first = res.UploadID
		}
	}
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathImagesUploads, apiTestToken,
		jsonBytes(t, agentapi.ImageUploadInitRequest{Kind: "load", Filename: "more.tar", Size: 1}), nil)
	if rec.Code != http.StatusInsufficientStorage {
		t.Fatalf("quota = %d (%s)", rec.Code, rec.Body)
	}
	// A node clock far past every session's expiry reclaims them at the next
	// init; the staging files must go with the rows.
	up.now = func() time.Time { return time.Now().Add(imageUploadTTL + time.Hour) }
	up.purge(up.now())
	if _, err := up.lookup(first); !errors.Is(err, uploadrepo.ErrNotFound) {
		t.Fatalf("expired session still present: %v", err)
	}
	entries, err := os.ReadDir(fx.imageInbox())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expiry left %d file(s) in the inbox", len(entries))
	}
}
