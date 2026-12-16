package agentcore

// P2b download: the one agent read whose success is a file body instead of a
// JSON envelope. The policy decision is the same three-ring check as the JSON
// reads (api_files.go); what changes is the response, which http.ServeContent
// owns so HEAD, Range, If-Modified-Since and Last-Modified keep their HTTP
// meaning.
//
// A download is a read and needs no approval. The 4 MiB byte bound that makes
// /v1/files/content safe does not apply here: the file is copied out of the
// open handle, never buffered. Upload and archive belong to other files.

import (
	"io/fs"
	"mime"
	"net/http"
	"os"

	"saopanel/internal/core/policy"
)

const apiPathFilesDownload = "/v1/files/download"

// handleFileDownload answers GET/HEAD /v1/files/download?path=. Only a regular
// file is served: a directory is an argument error (the path exists, this
// endpoint cannot stream it), a missing path is 404 and a policy denial is 403.
// Content-Disposition makes the browser save rather than render the bytes, and
// nosniff stops it from second-guessing the type ServeContent derives.
func (s *APIServer) handleFileDownload(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	f, info, ok := s.openFileForDownload(w, s.filePolicy(r), path, rid)
	if !ok {
		return
	}
	defer f.Close()
	s.auditSensitiveRead(r.Context(), rid, path, fileSensitive(path))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": info.Name()}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// ServeContent streams from the handle: Content-Length and Last-Modified
	// come from info, Range and the conditional requests are answered without
	// the file landing in memory.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// openFileForDownload applies the read policy and returns an open regular file.
// The Lstat before Open matters: opening a FIFO read-only blocks until a writer
// appears, so a non-regular leaf is refused before a handle exists. Stat after
// Open re-checks the handle itself, because the leaf may have been replaced
// between the two calls.
func (s *APIServer) openFileForDownload(w http.ResponseWriter, pol *policy.Policy,
	path, rid string) (*os.File, fs.FileInfo, bool) {
	d := pol.Decide(path, policy.ModeRead)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return nil, nil, false
	}
	info, err := os.Lstat(d.Path)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return nil, nil, false
	}
	if !info.Mode().IsRegular() {
		writeAPIFieldError(w, rid, "path", "path is not a regular file")
		return nil, nil, false
	}
	f, err := pol.Open(path, policy.ModeRead)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return nil, nil, false
	}
	info, err = f.Stat()
	if err != nil {
		f.Close()
		writeFileAPIError(w, err, rid)
		return nil, nil, false
	}
	if !info.Mode().IsRegular() {
		// O_NOFOLLOW stops a symlink swap, not a FIFO; the handle itself is
		// the last word on what was opened.
		f.Close()
		writeAPIFieldError(w, rid, "path", "path is not a regular file")
		return nil, nil, false
	}
	return f, info, true
}
