package agentcore

// P9-5 batch copy/move. The single-path endpoints stay byte-compatible; a body
// with a `paths` array is the Explorer's multi-selection paste. Every item runs
// through the pipeline on its own, so one conflict cannot roll back the files
// that already landed, and the response says per item what happened.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFilesMove = "/v1/files/move"
	// maxBatchPaths bounds one multi-selection request. The body is paths, not
	// content, so this is a UI sanity bound rather than a size limit.
	maxBatchPaths = 500

	apiToolFilesMove = "files.move"

	// conflict* are the Explorer's paste answers. error is the safe default;
	// overwrite/rename/skip are explicit operator choices from the dialog.
	conflictError     = "error"
	conflictOverwrite = "overwrite"
	conflictRename    = "rename"
	conflictSkip      = "skip"
)

// apiFileTransferRequest is the shared body of copy/move/rename. Path/Dest keep
// the original single-path shape; Paths is the batch selection. Items is the
// batch rename shape ({path,name}).
type apiFileTransferRequest struct {
	Path     string                `json:"path,omitempty"`
	Dest     string                `json:"dest,omitempty"`
	Paths    []string              `json:"paths,omitempty"`
	Conflict string                `json:"conflict,omitempty"`
	Items    []agentapi.FileRename `json:"items,omitempty"`
}

type apiFileTransferItem struct {
	Path       string `json:"path"`
	Dest       string `json:"dest,omitempty"`
	OK         bool   `json:"ok"`
	Skipped    bool   `json:"skipped,omitempty"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	SnapshotID string `json:"snapshot_id,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	Bytes      int64  `json:"bytes,omitempty"`
	TrashID    string `json:"trash_id,omitempty"`
}

type apiFileTransferResult struct {
	Items     []apiFileTransferItem `json:"items"`
	Succeeded int                   `json:"succeeded"`
	Skipped   int                   `json:"skipped"`
	Failed    int                   `json:"failed"`
}

func init() { writeToolMethod[apiToolFilesMove] = http.MethodPost }

// handleFileMove answers POST /v1/files/move. A body with Paths is a batch; a
// body with Path/Dest is the single move (rename across directories).
func (s *APIServer) handleFileMove(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileTransferRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if len(req.Paths) > 0 {
		s.runBatchTransfer(w, r, rid, req, true)
		return
	}
	s.runSingleMove(w, r, rid, req)
}

// runSingleMove is the one-pair move. It keeps the no-clobber rule of rename.
func (s *APIServer) runSingleMove(w http.ResponseWriter, r *http.Request, rid string, req apiFileTransferRequest) {
	if !checkBodyAbsPath(w, rid, "path", req.Path) || !checkBodyAbsPath(w, rid, "dest", req.Dest) {
		return
	}
	if filepath.Clean(req.Path) == filepath.Clean(req.Dest) {
		writeAPIFieldError(w, rid, "dest", "dest must differ from path")
		return
	}
	src := s.pol.DecideCreate(req.Path, policy.ModeWrite)
	if !src.Allowed {
		writePolicyDenied(w, rid, src.Reason)
		return
	}
	dst := s.pol.DecideCreate(req.Dest, policy.ModeWrite)
	if !dst.Allowed {
		writePolicyDenied(w, rid, dst.Reason)
		return
	}
	if _, err := os.Lstat(dst.Path); err == nil {
		writeDestExists(w, rid, dst.Path)
		return
	} else if !errors.Is(err, fs.ErrNotExist) {
		writeFileOpError(w, err, rid)
		return
	}
	if policy.WithinRoot(dst.Path, src.Path) {
		writeAPIFieldError(w, rid, "dest", "dest must not live inside the source")
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.move", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpMove, Path: src.Path, Dest: dst.Path}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileRenameResult{
			Path: src.Path, Dest: dst.Path, SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// runBatchTransfer is copy/move of a selection into one destination directory.
func (s *APIServer) runBatchTransfer(w http.ResponseWriter, r *http.Request, rid string, req apiFileTransferRequest, move bool) {
	if len(req.Paths) > maxBatchPaths {
		writeAPIFieldError(w, rid, "paths", fmt.Sprintf("paths must contain at most %d items", maxBatchPaths))
		return
	}
	dest, ok := s.transferDest(w, rid, req.Dest)
	if !ok {
		return
	}
	conflict, ok := parseConflict(w, rid, req.Conflict)
	if !ok {
		return
	}
	tool := "files.copy"
	if move {
		tool = "files.move"
	}
	result := apiFileTransferResult{Items: make([]apiFileTransferItem, 0, len(req.Paths))}
	for _, raw := range req.Paths {
		item := s.transferOne(r, raw, dest, conflict, move, tool)
		if item.Skipped {
			result.Skipped++
		} else if item.OK {
			result.Succeeded++
		} else {
			result.Failed++
		}
		result.Items = append(result.Items, item)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: result, RequestID: rid})
}

// transferDest applies policy and requires an existing directory.
func (s *APIServer) transferDest(w http.ResponseWriter, rid, raw string) (string, bool) {
	if !checkBodyAbsPath(w, rid, "dest", raw) {
		return "", false
	}
	d := s.pol.DecideCreate(raw, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return "", false
	}
	info, err := os.Stat(d.Path)
	if err != nil {
		writeFileOpError(w, err, rid)
		return "", false
	}
	if !info.IsDir() {
		writeAPIFieldError(w, rid, "dest", "dest must be an existing directory")
		return "", false
	}
	return d.Path, true
}

func parseConflict(w http.ResponseWriter, rid, raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", conflictError:
		return conflictError, true
	case conflictOverwrite, conflictRename, conflictSkip:
		return strings.ToLower(strings.TrimSpace(raw)), true
	default:
		writeAPIFieldError(w, rid, "conflict", "conflict must be error, overwrite, rename or skip")
		return "", false
	}
}

// transferOne resolves one source/target and runs exactly one pipeline request.
func (s *APIServer) transferOne(r *http.Request, raw, destDir, conflict string, move bool, tool string) apiFileTransferItem {
	item := apiFileTransferItem{Path: filepath.Clean(raw)}
	if !filepath.IsAbs(raw) || strings.ContainsRune(raw, 0) {
		item.Code, item.Error = "args_invalid", "path must be an absolute path"
		return item
	}
	src := s.pol.DecideCreate(raw, policy.ModeWrite)
	if !src.Allowed {
		item.Code, item.Error = "path_denied", src.Reason
		return item
	}
	info, err := os.Lstat(src.Path)
	if err != nil {
		item.Code, item.Error = fileOpCode(err), "source cannot be read"
		return item
	}
	target, skipped, code := s.transferTarget(src.Path, destDir, conflict)
	item.Dest = target
	if code != "" {
		item.Code, item.Error = code, "cannot resolve the destination"
		return item
	}
	if skipped {
		item.Skipped = true
		return item
	}
	if policy.WithinRoot(target, src.Path) && info.IsDir() {
		item.Code, item.Error = "args_invalid", "dest must not live inside the source"
		return item
	}
	ops := transferOps(src.Path, target, info, conflict, move)
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: tool, Actor: apiLocalAdminActor, Ops: ops,
	})
	if err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	item.OK, item.SnapshotID = true, res.SnapshotID
	item.SHA256, item.Bytes = res.SHA256, res.Bytes
	return item
}

// transferTarget applies the conflict answer. Overwrite is expressed as "the
// destination is the same name"; transferOps adds the remove op.
func (s *APIServer) transferTarget(src, destDir, conflict string) (target string, skipped bool, code string) {
	target = filepath.Join(destDir, filepath.Base(src))
	if filepath.Clean(target) == filepath.Clean(src) {
		return target, false, "dest_exists"
	}
	_, err := os.Lstat(target)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return target, false, fileOpCode(err)
	}
	if !exists {
		return target, false, ""
	}
	switch conflict {
	case conflictSkip:
		return target, true, ""
	case conflictRename:
		return uniqueDestName(target), false, ""
	case conflictOverwrite:
		return target, false, ""
	default:
		return target, false, "dest_exists"
	}
}

// transferOps builds the pipeline sequence. Overwrite removes the target first
// so the tree copy's own no-clobber check still holds.
func transferOps(src, target string, info fs.FileInfo, conflict string, move bool) []pipeline.Op {
	overwrite := conflict == conflictOverwrite
	if move {
		return []pipeline.Op{{Kind: pipeline.OpMove, Path: src, Dest: target, Overwrite: overwrite}}
	}
	kind := pipeline.OpCopyTree
	if info.Mode().IsRegular() {
		kind = pipeline.OpCopy
	}
	op := pipeline.Op{Kind: kind, Path: src, Dest: target, Overwrite: overwrite}
	return []pipeline.Op{inheritOwner(op, filepath.Dir(target))}
}

// uniqueDestName appends " (n)" before the extension. It is the "keep both"
// answer of the conflict dialog.
func uniqueDestName(target string) string {
	dir, base := filepath.Split(target)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i < 10_000; i++ {
		candidate := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Lstat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate
		}
	}
	return target
}

// fileOpCode / fileOpMessage translate pipeline errors for one batch item
// without writing a response: the batch continues after a failure.
func fileOpCode(err error) string {
	var denied *policy.DeniedError
	switch {
	case errors.As(err, &denied):
		return "path_denied"
	case errors.Is(err, fs.ErrNotExist):
		return "path_not_found"
	case errors.Is(err, fs.ErrExist):
		return "dest_exists"
	case errors.Is(err, fs.ErrPermission):
		return "path_denied"
	default:
		return "internal"
	}
}

func fileOpMessage(err error) string {
	if err == nil {
		return ""
	}
	switch fileOpCode(err) {
	case "path_denied":
		return "policy or the operating system refused the path"
	case "path_not_found":
		return "path does not exist"
	case "dest_exists":
		return "destination already exists"
	default:
		return "file operation failed"
	}
}
