package agentcore

// Read-side file browsing for the agent API: the P2a GET surface. Every path
// here is checked by the agent-side three-ring policy: the client never
// supplies a root and never gets an unchecked os.ReadFile. Nothing in this file
// mutates the filesystem; the write surface lives in api_files_write.go
// (content PUT, delete), api_files_write_ops.go (mkdir, rename, copy, chmod)
// and api_files_trash.go (list, restore, purge). Upload, download and archive
// live in api_files_upload.go, api_files_download.go and api_files_archive.go.
//
// A path with ".." is passed to policy unmodified: policy rejects it instead of
// letting filepath.Clean hide the traversal attempt. Only after policy allows
// the path is it cleaned for the response.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFiles        = "/v1/files"
	apiPathFilesRoots   = "/v1/files/roots"
	apiPathFilesStat    = "/v1/files/stat"
	apiPathFilesContent = "/v1/files/content"
	apiPathFilesSearch  = "/v1/files/search"

	fileListDefaultLimit = 200
	fileListMaxLimit     = 1000

	// fileContentMaxBytes is the §9.6 small-read bound. A larger file must use
	// the download endpoint, which P2a does not implement.
	fileContentMaxBytes = 4 << 20
	fileContentMaxRead  = fileContentMaxBytes + 1
)

// handleFileRoots answers GET /v1/files/roots. A full-root policy publishes
// "/" as the one writable root; the allowlist policy keeps its managed and
// workspace rings and never advertises the system ring.
func (s *APIServer) handleFileRoots(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	roots := s.fileRoots(s.filePolicy(r))
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.FileRoots{Roots: roots}, RequestID: rid,
	})
}

// fileRoots renders the request's policy as browsable roots. A read-only
// client JWT never sees "/": its policy is the managed allowlist (M-1).
func (s *APIServer) fileRoots(pol *policy.Policy) []agentapi.FileRoot {
	if pol.FullRoot() {
		return []agentapi.FileRoot{{Path: "/", Zone: string(policy.ZoneRoot), Write: true}}
	}
	seen := make(map[string]bool)
	roots := make([]agentapi.FileRoot, 0)
	for _, zone := range []policy.Zone{policy.ZoneManaged, policy.ZoneWorkspace} {
		for _, root := range pol.Roots(zone) {
			if seen[root] {
				continue
			}
			seen[root] = true
			roots = append(roots, agentapi.FileRoot{Path: root, Zone: string(zone), Write: false})
		}
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].Path < roots[j].Path })
	return roots
}

// handleFileList answers GET /v1/files?path=&limit=. It is opened through
// policy.Open so the final component cannot be swapped for a symlink.
func (s *APIServer) handleFileList(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	f, err := s.filePolicy(r).Open(path, policy.ModeRead)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	if !info.IsDir() {
		writeAPIFieldError(w, rid, "path", "path is not a directory")
		return
	}
	limit, offset := fileListLimit(r), fileListOffset(r)
	dirents, truncated, err := readFileListDir(f, offset+limit+1)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	base := filepath.Clean(path)
	items := make([]agentapi.FileEntry, 0, len(dirents))
	hiddenCount := 0
	showHidden := fileListHidden(r)
	for _, de := range dirents {
		// The allowlist hides dot entries because they never inherit a parent
		// grant. The full-root Explorer sees them; its hidden toggle is a query
		// flag, not a policy rule.
		if !showHidden && strings.HasPrefix(de.Name(), ".") {
			hiddenCount++
			continue
		}
		fi, err := de.Info()
		if err != nil {
			continue
		}
		items = append(items, newFileEntry(filepath.Join(base, de.Name()), de.Name(), fi))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	page, hasMore := fileListPage(items, offset, limit)
	truncated = truncated && offset+limit < fileListScanMax
	hasMore = hasMore || truncated
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileList{
			Path: base, Items: page, Limit: limit, Offset: offset, Total: len(items),
			HasMore: hasMore, HiddenCount: hiddenCount,
		},
		RequestID: rid,
	})
}

// handleFileStat answers GET /v1/files/stat?path=. It stats without opening so
// a FIFO or device in an allowed tree cannot block a request; the path check
// still runs first.
func (s *APIServer) handleFileStat(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	pol := s.filePolicy(r)
	d := pol.Decide(path, policy.ModeRead)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return
	}
	// Lstat the logical name so a symlink is reported as a link; the policy has
	// already resolved and allowed the target.
	logical := filepath.Clean(path)
	info, err := os.Lstat(logical)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	entry := newFileEntry(logical, info.Name(), info)
	entry.ETag = s.fileStatETag(pol, d.Path, info)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: entry, RequestID: rid})
}

// fileStatETag is the content-addressed etag a client needs to build If-Match
// without reading the file first (§7.5). It is best-effort by design: a stat
// answers 200 even when the bytes cannot be read, because the metadata is still
// valid and a read failure is not a missing path. Empty means "no etag": a
// directory or non-regular leaf has no content, a file over the 4 MiB read
// bound is not hashed, and an unreadable file is reported with a warning
// rather than failing the request.
//
// The hash is the same one the write endpoints report (fileETag), so a client
// can take this value straight into If-Match.
func (s *APIServer) fileStatETag(pol *policy.Policy, path string, info fs.FileInfo) string {
	if !info.Mode().IsRegular() || info.Size() > fileContentMaxBytes {
		return ""
	}
	f, err := pol.Open(path, policy.ModeRead)
	if err != nil {
		s.log.Warn("agent api: stat etag open failed", "err", err)
		return ""
	}
	defer f.Close()
	h := sha256.New()
	// fileContentMaxRead is one byte past the bound: if the file grew between
	// Lstat and this read, the extra byte proves it and no stale etag is sent.
	n, err := io.Copy(h, io.LimitReader(f, fileContentMaxRead))
	if err != nil {
		s.log.Warn("agent api: stat etag read failed", "err", err)
		return ""
	}
	if n > fileContentMaxBytes {
		return ""
	}
	return fileETag(hex.EncodeToString(h.Sum(nil)))
}

// handleFileContent answers GET /v1/files/content?path= with raw bytes. Success
// is application/octet-stream without an envelope (§5.3); every failure is the
// usual JSON envelope.
func (s *APIServer) handleFileContent(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileAPIWired(w, rid) {
		return
	}
	path, ok := apiFilePath(w, r, rid)
	if !ok {
		return
	}
	f, ok := s.openFileForContent(w, s.filePolicy(r), path, rid)
	if !ok {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, fileContentMaxRead))
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	if len(data) > fileContentMaxBytes {
		// The file grew between Stat and read; the bound still holds.
		writeFileTooLarge(w, rid)
		return
	}
	s.auditSensitiveRead(r.Context(), rid, path, fileSensitive(path))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// openFileForContent applies the policy and returns a regular file within the
// read bound. It writes its own failure and returns ok=false. The Lstat before
// Open matters: opening a FIFO read-only blocks until a writer appears, so a
// non-regular leaf is refused before the handle exists.
func (s *APIServer) openFileForContent(w http.ResponseWriter, pol *policy.Policy,
	path, rid string) (*os.File, bool) {
	d := pol.Decide(path, policy.ModeRead)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return nil, false
	}
	info, err := os.Lstat(d.Path)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return nil, false
	}
	if !info.Mode().IsRegular() {
		writeAPIFieldError(w, rid, "path", "path is not a regular file")
		return nil, false
	}
	if info.Size() > fileContentMaxBytes {
		writeFileTooLarge(w, rid)
		return nil, false
	}
	f, err := pol.Open(path, policy.ModeRead)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return nil, false
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		writeFileAPIError(w, err, rid)
		return nil, false
	}
	if !fi.Mode().IsRegular() {
		f.Close()
		writeAPIFieldError(w, rid, "path", "path is not a regular file")
		return nil, false
	}
	if fi.Size() > fileContentMaxBytes {
		f.Close()
		writeFileTooLarge(w, rid)
		return nil, false
	}
	return f, true
}

// apiFilePath reads and validates the path argument. Empty, NUL and relative
// paths are argument errors (§9.6); everything else goes to the policy, which
// rejects ".." and paths outside the allowlist.
func apiFilePath(w http.ResponseWriter, r *http.Request, rid string) (string, bool) {
	return apiAbsPathArg(w, r, rid, "path")
}

// apiAbsPathArg is apiFilePath for any query parameter that names an absolute
// path. The field name goes into details.field so a client can tell which
// argument it got wrong when a request carries more than one.
func apiAbsPathArg(w http.ResponseWriter, r *http.Request, rid, field string) (string, bool) {
	path := r.URL.Query().Get(field)
	switch {
	case path == "":
		writeAPIFieldError(w, rid, field, field+" is required")
	case strings.ContainsRune(path, 0):
		writeAPIFieldError(w, rid, field, field+" contains NUL")
	case !filepath.IsAbs(path):
		writeAPIFieldError(w, rid, field, field+" must be absolute")
	default:
		return path, true
	}
	return "", false
}

func fileListLimit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return fileListDefaultLimit
	}
	if n > fileListMaxLimit {
		return fileListMaxLimit
	}
	return n
}

// newFileEntry renders one fs.FileInfo into the wire shape. ModTime is UTC so
// two agents cannot disagree about the offset of the same instant.
func newFileEntry(path, name string, fi fs.FileInfo) agentapi.FileEntry {
	target := fileFollowInfo(path, fi)
	uid, gid := fileOwner(fi)
	return agentapi.FileEntry{
		Name:       name,
		Path:       path,
		Dir:        target.IsDir(),
		Size:       fi.Size(),
		Mode:       fi.Mode().String(),
		Perm:       fmt.Sprintf("%04o", fi.Mode().Perm()),
		ModTime:    fi.ModTime().UTC(),
		UID:        uid,
		GID:        gid,
		Symlink:    fi.Mode()&os.ModeSymlink != 0,
		LinkTarget: fileLinkTarget(path, fi),
		Sensitive:  fileSensitive(path),
	}
}

// writeAPIFieldError is the args_invalid shape with the offending field.
func writeAPIFieldError(w http.ResponseWriter, rid, field, msg string) {
	writeAPIJSON(w, http.StatusUnprocessableEntity, agentapi.Envelope{
		Error: &agentapi.Error{
			Code: "args_invalid", Message: msg,
			Details: map[string]any{"field": field}, RequestID: rid,
		},
		RequestID: rid,
	})
}

// writePolicyDenied maps a policy decision to path_denied. The reason is the
// policy's stable string; the denied path itself is never echoed.
func writePolicyDenied(w http.ResponseWriter, rid, reason string) {
	writeAPIJSON(w, http.StatusForbidden, agentapi.Envelope{
		Error: &agentapi.Error{
			Code: "path_denied", Message: "path is not allowed by policy",
			Details: map[string]any{"reason": reason}, RequestID: rid,
		},
		RequestID: rid,
	})
}

// writeFileAPIError is the single translation from an open/stat error to the
// wire. It never includes the operating system's message: that message carries
// the absolute path.
func writeFileAPIError(w http.ResponseWriter, err error, rid string) {
	var denied *policy.DeniedError
	switch {
	case errors.As(err, &denied):
		writePolicyDenied(w, rid, denied.Reason)
	case errors.Is(err, fs.ErrNotExist):
		writeAPIError(w, http.StatusNotFound, "path_not_found", "path does not exist", rid)
	case errors.Is(err, fs.ErrPermission):
		writeAPIError(w, http.StatusForbidden, "path_denied", "path cannot be read", rid)
	default:
		writeAPIError(w, http.StatusForbidden, "path_denied", "path cannot be read", rid)
	}
}

func writeFileTooLarge(w http.ResponseWriter, rid string) {
	writeAPIError(w, http.StatusRequestEntityTooLarge, "payload_too_large",
		"file exceeds the 4 MiB read limit", rid)
}
