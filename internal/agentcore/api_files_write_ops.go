package agentcore

// P2b-3 file operations other than a byte write: mkdir, rename, copy and
// chmod. Every handler follows the same shape — JSON body, policy precheck,
// one pipeline request, one envelope — so no new endpoint can forget the
// snapshot, the verify or the audit.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

// decodeFileJSON reads a small JSON body. The write body has its own 4 MiB
// reader; these bodies are paths and modes, so 64 KiB is already generous.
func decodeFileJSON(w http.ResponseWriter, r *http.Request, rid string, v any) bool {
	if r.ContentLength > fileJSONBodyMaxBytes {
		writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, fileJSONBodyMaxBytes))
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writePayloadTooLarge(w, rid, "request body exceeds the JSON endpoint limit")
		} else {
			writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid",
				"request body is not valid JSON", rid)
		}
		return false
	}
	return true
}

// checkBodyAbsPath validates one absolute path from a JSON body. Query paths
// use apiAbsPathArg; the rules and the field detail are the same.
func checkBodyAbsPath(w http.ResponseWriter, rid, field, path string) bool {
	switch {
	case path == "":
		writeAPIFieldError(w, rid, field, field+" is required")
	case strings.ContainsRune(path, 0):
		writeAPIFieldError(w, rid, field, field+" contains NUL")
	case !filepath.IsAbs(path):
		writeAPIFieldError(w, rid, field, field+" must be absolute")
	default:
		return true
	}
	return false
}

// parseFileMode accepts 1–4 octal digits (an optional leading zero is
// ignored) in the range 0–7777 and maps setuid/setgid/sticky to Go's FileMode,
// which is not the numeric Unix encoding.
func parseFileMode(raw string, fallback os.FileMode) (os.FileMode, uint32, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback, uint32(fallback.Perm()), nil
	}
	if len(s) > 1 && s[0] == '0' {
		s = s[1:]
	}
	if s == "" || len(s) > 4 {
		return 0, 0, errors.New("mode must be 1-4 octal digits (0-7777)")
	}
	var v uint32
	for _, c := range s {
		if c < '0' || c > '7' {
			return 0, 0, errors.New("mode must be 1-4 octal digits (0-7777)")
		}
		v = v*8 + uint32(c-'0')
	}
	if v > 0o7777 {
		return 0, 0, errors.New("mode must be 1-4 octal digits (0-7777)")
	}
	mode := os.FileMode(v & 0o777)
	if v&0o4000 != 0 {
		mode |= os.ModeSetuid
	}
	if v&0o2000 != 0 {
		mode |= os.ModeSetgid
	}
	if v&0o1000 != 0 {
		mode |= os.ModeSticky
	}
	return mode, v, nil
}

// parentOwnerFields is the UID/GID a newly created path inherits from its
// parent directory. A non-root agent gets -1/-1, which the pipeline reads as
// "keep the owner the operating system assigned" (it could not chown anyway).
func parentOwnerFields(path string) (uid, gid int) {
	if uid, gid, ok := pipeline.ParentOwner(path); ok {
		return uid, gid
	}
	return -1, -1
}

// inheritOwner stamps a create operation with the owner of the directory named
// by from, so the new inode does not stay owned by the agent.
func inheritOwner(op pipeline.Op, from string) pipeline.Op {
	op.UID, op.GID = parentOwnerFields(from)
	return op
}

// extractEntryOwner is inheritOwner for an entry landing in dest: when dest is
// created by this same request, the entry inherits the owner dest itself gets.
func extractEntryOwner(op pipeline.Op, dest, target string) pipeline.Op {
	if _, err := os.Lstat(dest); err != nil {
		return inheritOwner(op, dest)
	}
	return inheritOwner(op, target)
}

// handleFileMkdir answers POST /v1/files/directories.
func (s *APIServer) handleFileMkdir(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req agentapi.FileMkdirRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return
	}
	mode, _, err := parseFileMode(req.Mode, 0o755)
	if err != nil {
		writeAPIFieldError(w, rid, "mode", err.Error())
		return
	}
	d := s.pol.DecideCreate(req.Path, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return
	}
	if _, statErr := os.Lstat(d.Path); statErr == nil {
		writeAPIErrorDetails(w, http.StatusConflict, "path_exists",
			"path already exists", rid, map[string]any{"path": d.Path})
		return
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		writeFileOpError(w, statErr, rid)
		return
	}
	// MkdirAll applies the process umask, so an OpMkdir alone would turn a
	// requested 0750 into 0700 under umask 0077. A second pipeline op makes the
	// requested mode exact (including sticky/setgid bits, which OpMkdir drops);
	// both ops share one snapshot and one audit row. The owner is inherited
	// first and the chmod runs second, because a chown clears setuid/setgid.
	ops := []pipeline.Op{
		inheritOwner(pipeline.Op{Kind: pipeline.OpMkdir, Path: d.Path, Mode: mode}, d.Path),
		{Kind: pipeline.OpChmod, Path: d.Path, Mode: mode},
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.mkdir", Actor: apiLocalAdminActor, Ops: ops,
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.FileMkdirResult{Path: d.Path, SnapshotID: res.SnapshotID},
		RequestID: rid,
	})
}

// preparePathPair applies the policy and the no-clobber rule shared by rename
// and copy. needRegular refuses a directory for copy, whose pipeline primitive
// streams one file.
func (s *APIServer) preparePathPair(w http.ResponseWriter, rid string, req agentapi.FilePathPair, needRegular bool) (string, string, bool) {
	if !checkBodyAbsPath(w, rid, "path", req.Path) || !checkBodyAbsPath(w, rid, "dest", req.Dest) {
		return "", "", false
	}
	if filepath.Clean(req.Path) == filepath.Clean(req.Dest) {
		writeAPIFieldError(w, rid, "dest", "dest must differ from path")
		return "", "", false
	}
	src := s.pol.DecideCreate(req.Path, policy.ModeWrite)
	if !src.Allowed {
		writePolicyDenied(w, rid, src.Reason)
		return "", "", false
	}
	info, err := os.Lstat(src.Path)
	if err != nil {
		writeFileOpError(w, err, rid)
		return "", "", false
	}
	if needRegular && !info.Mode().IsRegular() {
		writeAPIFieldError(w, rid, "path", "copy supports regular files only")
		return "", "", false
	}
	dst := s.pol.DecideCreate(req.Dest, policy.ModeWrite)
	if !dst.Allowed {
		writePolicyDenied(w, rid, dst.Reason)
		return "", "", false
	}
	if _, err := os.Lstat(dst.Path); err == nil {
		writeDestExists(w, rid, dst.Path)
		return "", "", false
	} else if !errors.Is(err, fs.ErrNotExist) {
		writeFileOpError(w, err, rid)
		return "", "", false
	}
	return src.Path, dst.Path, true
}

// handleFileRename answers POST /v1/files/rename. A body with Items is the
// Explorer's batch rename; the original path/dest pair stays the single form.
func (s *APIServer) handleFileRename(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileTransferRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if len(req.Items) > 0 {
		s.runBatchRename(w, r, rid, req.Items)
		return
	}
	pair := agentapi.FilePathPair{Path: req.Path, Dest: req.Dest}
	src, dst, ok := s.preparePathPair(w, rid, pair, false)
	if !ok {
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.rename", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpRename, Path: src, Dest: dst}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.FileRenameResult{Path: src, Dest: dst, SnapshotID: res.SnapshotID},
		RequestID: rid,
	})
}

// handleFileChmod answers POST /v1/files/chmod. Only the mode is mutable;
// chown is not in v1 (§9.6).
func (s *APIServer) handleFileChmod(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req agentapi.FileChmodRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return
	}
	mode, octal, err := parseFileMode(req.Mode, 0)
	if err != nil || strings.TrimSpace(req.Mode) == "" {
		writeAPIFieldError(w, rid, "mode", "mode must be 1-4 octal digits (0-7777)")
		return
	}
	d := s.pol.DecideCreate(req.Path, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return
	}
	if _, err := os.Lstat(d.Path); err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.chmod", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpChmod, Path: d.Path, Mode: mode}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileChmodResult{
			Path: d.Path, Mode: fmtOctal(octal), SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// fmtOctal is the canonical four-digit permission string ("0644", "1777").
func fmtOctal(v uint32) string {
	const digits = "01234567"
	out := [4]byte{'0', '0', '0', '0'}
	for i := 3; i >= 0; i-- {
		out[i] = digits[v&7]
		v >>= 3
	}
	return string(out[:])
}

// writeDestExists is the 409 for a rename/copy/restore target that is already
// there. The pipeline never overwrites such a target; this check makes the
// refusal a 409 instead of an os.Rename that silently replaced bytes.
func writeDestExists(w http.ResponseWriter, rid, dest string) {
	writeAPIErrorDetails(w, http.StatusConflict, "dest_exists",
		"destination already exists", rid, map[string]any{"dest": dest})
}

// writeFileOpError is the single translation from a pipeline/policy error to
// the wire. It never includes the operating system message: that message
// carries the absolute path.
func writeFileOpError(w http.ResponseWriter, err error, rid string) {
	var denied *policy.DeniedError
	switch {
	case errors.As(err, &denied):
		writePolicyDenied(w, rid, denied.Reason)
	case errors.Is(err, fs.ErrNotExist):
		writeAPIError(w, http.StatusNotFound, "path_not_found", "path does not exist", rid)
	case errors.Is(err, fs.ErrExist):
		writeAPIError(w, http.StatusConflict, "dest_exists", "destination already exists", rid)
	case errors.Is(err, pipeline.ErrBadOp):
		writeAPIError(w, http.StatusUnprocessableEntity, "args_invalid",
			"operation is not valid for this path", rid)
	case errors.Is(err, fs.ErrPermission):
		writePolicyDenied(w, rid, "not_writable")
	case errors.Is(err, pipeline.ErrVerify), errors.Is(err, pipeline.ErrRollback),
		errors.Is(err, pipeline.ErrNoRollback):
		writeAPIError(w, http.StatusInternalServerError, "internal", "file operation failed", rid)
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal", "file operation failed", rid)
	}
}

func writeFileWriteTooLarge(w http.ResponseWriter, rid string) {
	writePayloadTooLarge(w, rid, "file write exceeds the 4 MiB limit")
}

func writePayloadTooLarge(w http.ResponseWriter, rid, msg string) {
	writeAPIError(w, http.StatusRequestEntityTooLarge, "payload_too_large", msg, rid)
}

func writePreconditionFailed(w http.ResponseWriter, rid, current string) {
	writeAPIErrorDetails(w, http.StatusConflict, "precondition_failed",
		"file etag does not match If-Match", rid,
		map[string]any{"current_etag": current})
}

// writeAPIErrorDetails is writeAPIError plus machine-readable details.
func writeAPIErrorDetails(w http.ResponseWriter, status int, code, msg, rid string, details map[string]any) {
	writeAPIJSON(w, status, agentapi.Envelope{
		Error: &agentapi.Error{
			Code: code, Message: msg, Details: details, RequestID: rid,
		},
		RequestID: rid,
	})
}
