package agentcore

// P9-6: the node-side attachment directory, meta.json and its chunked commit.
// The fixture is the upload one: the same surface writes original.bin, so a
// test that re-implemented chunking would test the test.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"saopanel/pkg/agentapi"
)

func attachmentInit(t *testing.T, fx *uploadFixture, req agentapi.AttachmentInitRequest) (agentapi.AttachmentInitResult, int) {
	t.Helper()
	rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathAIAttachments, apiTestToken,
		jsonBytes(t, req), nil)
	if rec.Code != http.StatusCreated {
		return agentapi.AttachmentInitResult{}, rec.Code
	}
	return dataAs[agentapi.AttachmentInitResult](t, envelopeOf(t, rec)), rec.Code
}

func TestAttachmentInitCreatesDirectoryAndSession(t *testing.T) {
	fx := newUploadFixtureWith(t, true)
	data := uploadTestData(64 << 10)
	sum := sha256.Sum256(data)
	res, code := attachmentInit(t, fx, agentapi.AttachmentInitRequest{
		SessionID: "sess_0123456789abcdef", AttachmentID: "att_0123456789abcdef",
		Filename: "site.tar.gz", Mime: "application/gzip",
		Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
	})
	if code != http.StatusCreated {
		t.Fatalf("init status = %d", code)
	}
	if res.UploadID == "" || res.Chunks != 1 || res.Path == "" {
		t.Fatalf("init answer = %+v", res)
	}
	wantDir := filepath.Join(fx.root, "state", "ai", "attachments", "sess_0123456789abcdef", "att_0123456789abcdef")
	if res.Dir != wantDir || res.Path != filepath.Join(wantDir, "original.bin") {
		t.Fatalf("dir/path = %q/%q, want %q", res.Dir, res.Path, wantDir)
	}
	info, err := os.Stat(res.Dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("attachment dir: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(wantDir, "meta.json"))
	if err != nil {
		t.Fatalf("meta.json: %v", err)
	}
	var meta agentapi.AttachmentMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatalf("meta.json is not JSON: %v", err)
	}
	if meta.ID != "att_0123456789abcdef" || meta.SessionID != "sess_0123456789abcdef" ||
		meta.Filename != "site.tar.gz" || meta.Size != int64(len(data)) {
		t.Fatalf("meta = %+v", meta)
	}
	// The chunk and complete calls are the existing upload routes; the bytes land
	// in original.bin and the hash the agent verified is the declared one.
	chunk := fx.chunk(t, res.UploadID, 0, data)
	if chunk.Code != http.StatusOK {
		t.Fatalf("chunk: %d (%s)", chunk.Code, chunk.Body)
	}
	rec := fx.complete(t, res.UploadID)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: %d (%s)", rec.Code, rec.Body)
	}
	written := dataAs[agentapi.FileWriteResult](t, envelopeOf(t, rec))
	if written.Path != res.Path || written.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("write result = %+v", written)
	}
	got, err := os.ReadFile(res.Path)
	if err != nil || sha256.Sum256(got) != sum {
		t.Fatalf("original.bin: %v", err)
	}
}

func TestAttachmentDeleteRemovesDirectory(t *testing.T) {
	fx := newUploadFixtureWith(t, true)
	res, code := attachmentInit(t, fx, agentapi.AttachmentInitRequest{
		SessionID: "sess_0123456789abcdef", AttachmentID: "att_delete_me",
		Filename: "a.bin", Size: 4,
	})
	if code != http.StatusCreated {
		t.Fatalf("init status = %d", code)
	}
	if rec := fx.chunk(t, res.UploadID, 0, []byte("data")); rec.Code != http.StatusOK {
		t.Fatalf("chunk: %d", rec.Code)
	}
	if rec := fx.complete(t, res.UploadID); rec.Code != http.StatusOK {
		t.Fatalf("complete: %d", rec.Code)
	}
	path := apiPathAIAttachments + "/sess_0123456789abcdef/att_delete_me"
	rec := apiWriteBody(t, fx.s, http.MethodDelete, path, apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete: %d (%s)", rec.Code, rec.Body)
	}
	out := dataAs[agentapi.AttachmentDeleteResult](t, envelopeOf(t, rec))
	if !out.Removed || out.FreedBytes == 0 {
		t.Fatalf("delete answer = %+v", out)
	}
	if _, err := os.Stat(res.Dir); !os.IsNotExist(err) {
		t.Fatalf("attachment dir still exists: %v", err)
	}
	// A retried delete is a success with removed=false, not an error the panel
	// cannot act on.
	rec = apiWriteBody(t, fx.s, http.MethodDelete, path, apiTestToken, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("second delete: %d (%s)", rec.Code, rec.Body)
	}
	if again := dataAs[agentapi.AttachmentDeleteResult](t, envelopeOf(t, rec)); again.Removed {
		t.Fatalf("second delete removed something: %+v", again)
	}
}

func TestAttachmentInitRejectsPathEscapes(t *testing.T) {
	fx := newUploadFixtureWith(t, true)
	for _, req := range []agentapi.AttachmentInitRequest{
		{SessionID: "../etc", AttachmentID: "att_x", Filename: "a", Size: 1},
		{SessionID: "sess_ok", AttachmentID: "../../etc", Filename: "a", Size: 1},
		{SessionID: "sess_ok", AttachmentID: "att_x", Filename: "", Size: 1},
		{SessionID: "sess_ok", AttachmentID: "att_x", Filename: "a", Size: -1},
	} {
		rec := apiWriteBody(t, fx.s, http.MethodPost, apiPathAIAttachments, apiTestToken,
			jsonBytes(t, req), nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%+v: status = %d (%s)", req, rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(filepath.Join(fx.root, "etc")); !os.IsNotExist(err) {
		t.Fatalf("a rejected init created a directory: %v", err)
	}
}
