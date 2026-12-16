package agentcore

// P9-6: AI chat attachments stored on the node (docs/plan/21 §3.7.5).
//
// The panel keeps ai_attachments metadata; the bytes belong to the node the
// conversation was pinned to. An attachment is a directory under
// <agent-root>/state/ai/attachments/<session>/<attachment-id>/ holding:
//
//	original.bin   the uploaded file, written by the existing chunked transfer
//	meta.json      the declared name/mime/size/hash and the retention deadline
//
// Init is the only call that needs an approval (ai.attachment.upload): it binds
// the directory, the target path and the size. Chunks and complete then reuse
// /v1/files/uploads unchanged, so there is exactly one transfer protocol and one
// staging file implementation. DELETE removes the directory (ai.attachment.delete).
//
// Nothing here filters by extension: an agent has to accept arbitrary code and
// archives or the "build me a site" flow cannot upload a project.

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/uploadrepo"
	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
)

const (
	// apiPathAIAttachments is the attachment collection.
	apiPathAIAttachments = "/v1/ai/attachments"

	// attachmentBodyMaxBytes bounds the init metadata. It is not the data bound:
	// the file travels through the chunked session, never through this body.
	attachmentBodyMaxBytes = 64 << 10
	// attachmentNameMaxRunes bounds a display filename. It never becomes a path
	// component; the file on disk is always original.bin.
	attachmentNameMaxRunes = 255
	// attachmentMimeMax bounds the declared content type.
	attachmentMimeMax = 200
	// attachmentMode is the file mode of original.bin and meta.json inside an
	// attachment directory: readable by the agent only.
	attachmentMode = 0o600
	// attachmentDirMode keeps other local users out of the attachments tree.
	attachmentDirMode = 0o700
)

// attachmentSegment accepts exactly the id alphabet the panel and the agent
// mint: "sess_" + hex and "att_" + hex. A rejected value never reaches a path.
var attachmentSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// init registers the attachment tools with runWrite's method table, exactly as
// the site surface registers its own writes.
func init() {
	writeToolMethod[apiToolAIAttachmentUpload] = http.MethodPost
	writeToolMethod[apiToolAIAttachmentDelete] = http.MethodDelete
}

// routeAIAttachments dispatches the two attachment routes. It reports false for
// a path it does not own so the caller answers the ordinary JSON 404.
func (s *APIServer) routeAIAttachments(w http.ResponseWriter, r *http.Request, rid string) bool {
	if !strings.HasPrefix(r.URL.Path, apiPathAIAttachments) {
		return false
	}
	if r.URL.Path == apiPathAIAttachments {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.runWrite(w, r, apiToolAIAttachmentUpload, rid, s.handleAttachmentInit)
		return true
	}
	segs, ok := attachmentPathSegments(r.URL.Path)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such endpoint", rid)
		return true
	}
	s.routeAIAttachmentItem(w, r, rid, segs[0], segs[1])
	return true
}

// attachmentPathSegments splits the two path parameters. A malformed path is
// claimed (true) but returns no id, so the caller answers 404 instead of
// treating it as an unknown endpoint.
func attachmentPathSegments(p string) ([]string, bool) {
	rest, ok := strings.CutPrefix(p, apiPathAIAttachments+"/")
	if !ok || rest == "" || strings.HasSuffix(rest, "/") {
		return nil, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || !validAttachmentSegment(parts[0]) || !validAttachmentSegment(parts[1]) {
		return nil, false
	}
	return parts, true
}

func validAttachmentSegment(v string) bool { return attachmentSegment.MatchString(v) }

// routeAIAttachmentItem owns DELETE on one attachment directory.
func (s *APIServer) routeAIAttachmentItem(w http.ResponseWriter, r *http.Request, rid, session, id string) {
	if r.Method != http.MethodDelete {
		writeMethodNotAllowed(w, rid, http.MethodDelete)
		return
	}
	s.runWrite(w, r, apiToolAIAttachmentDelete, rid, func(w http.ResponseWriter, r *http.Request, rid string) {
		s.handleAttachmentDelete(w, rid, session, id)
	})
}

// attachmentDir resolves the directory of one attachment under the agent root
// and refuses anything that is not strictly inside the attachments tree.
func (s *APIServer) attachmentDir(session, id string) (string, bool) {
	if !validAttachmentSegment(session) || !validAttachmentSegment(id) {
		return "", false
	}
	root := filepath.Clean(paths.Under(s.attachmentRoot()).AIAttachments())
	dir := filepath.Clean(paths.Under(s.attachmentRoot()).AIAttachment(session, id))
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", false
	}
	return dir, true
}

// attachmentRoot is the install root whose state/ai/attachments tree this server
// owns. It is the same root the file writes and the upload staging use, so an
// attachment and the site it is extracted into share one filesystem view.
func (s *APIServer) attachmentRoot() string {
	if s.agent == nil {
		return paths.Root()
	}
	return agentRoot(s.agent.opts)
}

// handleAttachmentInit answers POST /v1/ai/attachments with 201. The directory
// and meta.json are written before the upload session exists: a session whose
// target directory vanished is unrecoverable, while an empty directory without
// a session is simply an abandoned attachment the panel sweeps.
func (s *APIServer) handleAttachmentInit(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.uploadWired(w, rid) {
		return
	}
	var req agentapi.AttachmentInitRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	id, dir, target, meta, ok := s.prepareAttachment(w, rid, &req)
	if !ok {
		return
	}
	sess, err := s.uploads.create(r.Context(), uploadCreateInput{
		path: target, size: req.Size, sha256: meta.SHA256, mode: "0600",
		precondition: uploadrepo.PreconditionCreate, actor: apiLocalAdminActor,
		approvalID: strings.TrimSpace(r.Header.Get(apiApprovalJTIHeader)),
	})
	if err != nil {
		// The directory is abandoned; remove it so a failed init leaves nothing.
		_ = os.RemoveAll(dir)
		writeUploadRepoError(w, err, rid)
		return
	}
	w.Header().Set("Location", apiPathAIAttachments+"/"+meta.SessionID+"/"+id)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true,
		Data: agentapi.AttachmentInitResult{
			AttachmentID: id, UploadID: sess.ID,
			UploadURL: apiPathFilesUploads + "/" + sess.ID,
			Dir:       dir, Path: target, Size: sess.Size,
			ChunkSize: sess.ChunkSize, Chunks: chunkCount(sess.Size, sess.ChunkSize),
			MaxBytes: s.uploads.maxBytes, ExpiresAt: sess.ExpiresAt,
		},
		RequestID: rid,
	})
}

// prepareAttachment validates the request, resolves and creates the directory
// and writes meta.json. A failure has already written the answer.
func (s *APIServer) prepareAttachment(w http.ResponseWriter, rid string,
	req *agentapi.AttachmentInitRequest) (string, string, string, agentapi.AttachmentMeta, bool) {
	if !checkAttachmentRequest(w, rid, req) {
		return "", "", "", agentapi.AttachmentMeta{}, false
	}
	id := strings.TrimSpace(req.AttachmentID)
	if id == "" {
		minted, err := newUploadID()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, "internal", "cannot mint an attachment id", rid)
			return "", "", "", agentapi.AttachmentMeta{}, false
		}
		id = "att_" + minted
	}
	dir, ok := s.attachmentDir(strings.TrimSpace(req.SessionID), id)
	if !ok {
		writeAPIFieldError(w, rid, "attachment_id", "attachment_id is not a valid path segment")
		return "", "", "", agentapi.AttachmentMeta{}, false
	}
	target := filepath.Join(dir, "original.bin")
	// The target must be allowed by this node's policy before a directory is
	// created for it. Under P9's full-root policy that is always true; a
	// restrictive test node still refuses early instead of failing at complete.
	if d := s.pol.DecideCreate(target, policy.ModeWrite); !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return "", "", "", agentapi.AttachmentMeta{}, false
	}
	if err := os.MkdirAll(dir, attachmentDirMode); err != nil {
		writeFileOpError(w, err, rid)
		return "", "", "", agentapi.AttachmentMeta{}, false
	}
	meta := agentapi.AttachmentMeta{
		ID: id, SessionID: strings.TrimSpace(req.SessionID),
		Filename: strings.TrimSpace(req.Filename), Mime: strings.TrimSpace(req.Mime),
		Size: req.Size, SHA256: strings.ToLower(strings.TrimSpace(req.SHA256)),
		CreatedAt: s.now().UTC(), ExpiresAt: strings.TrimSpace(req.ExpiresAt),
	}
	if err := writeAttachmentMeta(dir, meta); err != nil {
		writeFileOpError(w, err, rid)
		return "", "", "", agentapi.AttachmentMeta{}, false
	}
	return id, dir, target, meta, true
}

// writeAttachmentMeta writes meta.json atomically inside the directory.
func writeAttachmentMeta(dir string, meta agentapi.AttachmentMeta) error {
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".meta.json.tmp")
	if err := os.WriteFile(tmp, raw, attachmentMode); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "meta.json"))
}

// handleAttachmentDelete answers DELETE /v1/ai/attachments/{session}/{id}: the
// directory is removed whole, so original.bin, meta.json and any staged file the
// AI wrote next to them go together. A missing directory is still a success
// (removed=false): a retried delete must not report an error the panel cannot act on.
func (s *APIServer) handleAttachmentDelete(w http.ResponseWriter, rid, session, id string) {
	dir, ok := s.attachmentDir(session, id)
	if !ok {
		writeAPIError(w, http.StatusNotFound, "not_found", "no such attachment", rid)
		return
	}
	var freed int64
	existed := false
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			writeAPIError(w, http.StatusConflict, "args_invalid", "attachment path is not a directory", rid)
			return
		}
		existed, freed = true, dirSize(dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		writeFileOpError(w, err, rid)
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.AttachmentDeleteResult{
			SessionID: session, AttachmentID: id,
			Removed: existed, FreedBytes: freed,
		},
		RequestID: rid,
	})
}

// dirSize sums the regular files of one attachment directory. It is bounded in
// practice by the upload limit and is used for the audit/answer only.
func dirSize(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

// checkAttachmentRequest validates the metadata before any filesystem change.
func checkAttachmentRequest(w http.ResponseWriter, rid string, req *agentapi.AttachmentInitRequest) bool {
	if !validAttachmentSegment(strings.TrimSpace(req.SessionID)) {
		writeAPIFieldError(w, rid, "session_id", "session_id is required and must be a safe path segment")
		return false
	}
	name := strings.TrimSpace(req.Filename)
	switch {
	case name == "":
		writeAPIFieldError(w, rid, "filename", "filename is required")
		return false
	case len([]rune(name)) > attachmentNameMaxRunes:
		writeAPIFieldError(w, rid, "filename", "filename is too long")
		return false
	case strings.ContainsRune(name, 0):
		writeAPIFieldError(w, rid, "filename", "filename contains NUL")
		return false
	}
	if len(req.Mime) > attachmentMimeMax {
		writeAPIFieldError(w, rid, "mime", "mime is too long")
		return false
	}
	if req.Size < 0 {
		writeAPIFieldError(w, rid, "size", "size must not be negative")
		return false
	}
	if req.Size > uploadMaxBytes {
		writeAPIFieldError(w, rid, "size", "attachment exceeds the upload limit")
		return false
	}
	if sha := strings.ToLower(strings.TrimSpace(req.SHA256)); sha != "" && !validSHA256(sha) {
		writeAPIFieldError(w, rid, "sha256", "sha256 must be 64 hexadecimal characters")
		return false
	}
	return true
}

func validSHA256(v string) bool {
	if len(v) != 64 {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
