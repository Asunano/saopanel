package agentcore

import (
	"archive/zip"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/policy"
)

// P2b-4 tests: the agent archive surface through real HTTP requests. Compress
// builds a real archive in state/work and writes it through the pipeline;
// extract stages the archive and moves its top level into the target.

func archiveCompressBody(t *testing.T, paths []string, dest, format string) []byte {
	t.Helper()
	return jsonBytes(t, apiFileCompressRequest{Paths: paths, Dest: dest, Format: format})
}

func archiveExtractBody(t *testing.T, path, dest string) []byte {
	t.Helper()
	return jsonBytes(t, apiFileExtractRequest{Path: path, Dest: dest})
}

func postArchive(t *testing.T, s *APIServer, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	return apiWriteBody(t, s, http.MethodPost, path, apiTestToken, body,
		map[string]string{"Content-Type": "application/json"})
}

func TestFileArchiveJSONBodyLimit(t *testing.T) {
	fx := newFileFixture(t)
	req := httptest.NewRequest(http.MethodPost, apiPathFilesCompress, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+apiTestToken)
	req.ContentLength = fileJSONBodyMaxBytes + 1
	rec := httptest.NewRecorder()
	fx.s.ServeHTTP(rec, req)
	wantAPIError(t, rec, http.StatusRequestEntityTooLarge, "payload_too_large")
}

func TestFileCompressZipAndTarGz(t *testing.T) {
	fx := newFileFixture(t)
	source := filepath.Join(fx.root, "www", "site")
	cases := []struct {
		name, dest, format, wantFormat string
	}{
		{"zip", filepath.Join(fx.root, "www", "site.zip"), "zip", "zip"},
		{"inferred tgz", filepath.Join(fx.root, "www", "site.tgz"), "", "tar.gz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postArchive(t, fx.s, apiPathFilesCompress,
				archiveCompressBody(t, []string{source}, tc.dest, tc.format))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (%s)", rec.Code, rec.Body)
			}
			res := dataAs[apiFileCompressResult](t, envelopeOf(t, rec))
			if res.Path != tc.dest || res.Format != tc.wantFormat {
				t.Fatalf("result = %+v", res)
			}
			if res.Stats.Files < 1 || res.Stats.Bytes <= 0 || res.Stats.Entries < 1 {
				t.Fatalf("stats = %+v", res.Stats)
			}
			if res.Bytes <= 0 || res.SHA256 == "" || res.SnapshotID == "" {
				t.Fatalf("pipeline result = %+v", res)
			}
			info, err := os.Stat(tc.dest)
			if err != nil || info.Size() != res.Bytes {
				t.Fatalf("archive stat = %v, %v (result bytes %d)", info, err, res.Bytes)
			}
		})
	}
}

func TestFileCompressRejectsBadSources(t *testing.T) {
	fx := newFileFixture(t)
	www := filepath.Join(fx.root, "www")
	source := filepath.Join(www, "site")
	work := filepath.Join(fx.root, "state", "work")
	writeFixture(t, filepath.Join(work, "inside.txt"), "x", 0o644)
	if err := fx.s.pol.AddGrant(policy.Grant{Path: work, Mode: "ro", Zone: "managed"}); err != nil {
		t.Fatalf("grant work dir: %v", err)
	}
	if err := os.Symlink(filepath.Join(www, "index.html"), filepath.Join(www, "link")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	writeFixture(t, filepath.Join(www, "a", "dup.txt"), "a", 0o644)
	writeFixture(t, filepath.Join(www, "b", "dup.txt"), "b", 0o644)
	cases := []struct {
		name string
		req  apiFileCompressRequest
		code string
	}{
		{"no paths", apiFileCompressRequest{Dest: filepath.Join(www, "x.zip")}, "args_invalid"},
		{"outside policy", apiFileCompressRequest{
			Paths: []string{"/etc/shadow"}, Dest: filepath.Join(www, "x.zip")}, "path_denied"},
		{"dest inside source", apiFileCompressRequest{
			Paths: []string{source}, Dest: filepath.Join(source, "x.zip")}, "args_invalid"},
		{"symlink source", apiFileCompressRequest{
			Paths: []string{filepath.Join(www, "link")}, Dest: filepath.Join(www, "x.zip")},
			"args_invalid"},
		{"work dir source", apiFileCompressRequest{
			Paths: []string{filepath.Join(work, "inside.txt")},
			Dest:  filepath.Join(www, "x.zip")}, "args_invalid"},
		{"duplicate names", apiFileCompressRequest{
			Paths: []string{filepath.Join(www, "a", "dup.txt"),
				filepath.Join(www, "b", "dup.txt")}, Dest: filepath.Join(www, "x.zip")},
			"args_invalid"},
		{"missing source", apiFileCompressRequest{
			Paths: []string{filepath.Join(www, "absent.txt")},
			Dest:  filepath.Join(www, "x.zip")}, "path_not_found"},
		{"bad format", apiFileCompressRequest{
			Paths: []string{source}, Dest: filepath.Join(www, "x.rar"), Format: "rar"},
			"args_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := postArchive(t, fx.s, apiPathFilesCompress, jsonBytes(t, tc.req))
			wantAPIError(t, rec, statusForArchiveCode(tc.code), tc.code)
		})
	}
}

func statusForArchiveCode(code string) int {
	switch code {
	case "path_denied":
		return http.StatusForbidden
	case "path_not_found":
		return http.StatusNotFound
	default:
		return http.StatusUnprocessableEntity
	}
}

func TestFileExtractRoundTrip(t *testing.T) {
	fx := newFileFixture(t)
	src := filepath.Join(fx.root, "www", "roundtrip")
	writeFixture(t, filepath.Join(src, "a.txt"), "alpha", 0o644)
	writeFixture(t, filepath.Join(src, "sub", "b.txt"), "beta", 0o644)
	archivePath := filepath.Join(fx.root, "data", "roundtrip.tar.gz")
	rec := postArchive(t, fx.s, apiPathFilesCompress,
		archiveCompressBody(t, []string{src}, archivePath, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("compress: status = %d (%s)", rec.Code, rec.Body)
	}
	dest := filepath.Join(fx.root, "data", "out")
	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, archivePath, dest))
	if rec.Code != http.StatusOK {
		t.Fatalf("extract: status = %d (%s)", rec.Code, rec.Body)
	}
	res := dataAs[apiFileExtractResult](t, envelopeOf(t, rec))
	if res.Dest != dest || res.Format != "tar.gz" || res.SnapshotID == "" {
		t.Fatalf("result = %+v", res)
	}
	if res.Stats.Files != 2 || res.Stats.Bytes != int64(len("alpha")+len("beta")) {
		t.Fatalf("stats = %+v", res.Stats)
	}
	for path, want := range map[string]string{
		filepath.Join(dest, "roundtrip", "a.txt"):        "alpha",
		filepath.Join(dest, "roundtrip", "sub", "b.txt"): "beta",
	} {
		body, err := os.ReadFile(path)
		if err != nil || string(body) != want {
			t.Fatalf("%s = %q, %v", path, body, err)
		}
	}
}

func TestFileExtractErrors(t *testing.T) {
	fx := newFileFixture(t)
	www := filepath.Join(fx.root, "www")
	evil := filepath.Join(www, "evil.zip")
	writeEvilZip(t, evil)
	rec := postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, evil, filepath.Join(www, "evil-out")))
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "extract_invalid")

	corrupt := filepath.Join(www, "corrupt.zip")
	writeFixture(t, corrupt, "not a zip", 0o644)
	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, corrupt, filepath.Join(www, "corrupt-out")))
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "extract_invalid")

	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, filepath.Join(www, "missing.zip"), filepath.Join(www, "out")))
	wantAPIError(t, rec, http.StatusNotFound, "path_not_found")

	bundle := filepath.Join(www, "site.zip")
	rec = postArchive(t, fx.s, apiPathFilesCompress,
		archiveCompressBody(t, []string{filepath.Join(www, "site")}, bundle, "zip"))
	if rec.Code != http.StatusOK {
		t.Fatalf("compress fixture: status = %d (%s)", rec.Code, rec.Body)
	}
	// The archive's top level is "site", which already exists in www.
	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, bundle, www))
	wantAPIError(t, rec, http.StatusConflict, "extract_target_exists")

	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, bundle, filepath.Join(www, "index.html")))
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")

	rec = postArchive(t, fx.s, apiPathFilesExtract,
		archiveExtractBody(t, filepath.Join(www, "index.html"), filepath.Join(www, "x")))
	wantAPIError(t, rec, http.StatusUnprocessableEntity, "args_invalid")
}

func writeEvilZip(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../evil.txt")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	if _, err := w.Write([]byte("pwn")); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close file: %v", err)
	}
}

func TestFileArchiveApprovalAndIdempotency(t *testing.T) {
	fx := newApprovalFixture(t)
	www := filepath.Join(fx.root, "www")
	body := archiveCompressBody(t, []string{filepath.Join(www, "index.html")},
		filepath.Join(www, "index.zip"), "zip")
	token := fx.mint(t, apiToolFilesCompress, http.MethodPost, apiPathFilesCompress, body, nil)
	if rec := fx.do(t, http.MethodPost, apiPathFilesCompress, body, token); rec.Code != http.StatusOK {
		t.Fatalf("approved compress: status = %d (%s)", rec.Code, rec.Body)
	}
	wrong := fx.mint(t, apiToolFilesMkdir, http.MethodPost, apiPathFilesCompress, body, nil)
	wantAPIError(t, fx.do(t, http.MethodPost, apiPathFilesCompress, body, wrong),
		http.StatusForbidden, codeApprovalToolMismatch)

	extractBody := archiveExtractBody(t, filepath.Join(www, "index.zip"),
		filepath.Join(www, "extracted"))
	extractToken := fx.mint(t, apiToolFilesExtract, http.MethodPost,
		apiPathFilesExtract, extractBody, nil)
	if rec := fx.do(t, http.MethodPost, apiPathFilesExtract, extractBody, extractToken); rec.Code != http.StatusOK {
		t.Fatalf("approved extract: status = %d (%s)", rec.Code, rec.Body)
	}
}

func TestFileArchiveIdempotency(t *testing.T) {
	fx := newIdemFixture(t)
	www := filepath.Join(fx.root, "www")
	body := archiveCompressBody(t, []string{filepath.Join(www, "index.html")},
		filepath.Join(www, "idem.zip"), "zip")
	key := "idem-archive-1"
	first := fx.do(t, http.MethodPost, apiPathFilesCompress, body, key, nil)
	if first.Code != http.StatusOK {
		t.Fatalf("first compress: status = %d (%s)", first.Code, first.Body)
	}
	second := fx.do(t, http.MethodPost, apiPathFilesCompress, body, key, nil)
	if second.Code != http.StatusOK {
		t.Fatalf("replay: status = %d (%s)", second.Code, second.Body)
	}
	if got := second.Header().Get(apiIdemReplayedHeader); got != "true" {
		t.Fatalf("replay header = %q", got)
	}
	if second.Body.String() != first.Body.String() {
		t.Fatalf("replay body = %q, want %q", second.Body, first.Body)
	}
	if n := fx.count(t); n != 1 {
		t.Fatalf("idempotency rows = %d, want 1", n)
	}
}
