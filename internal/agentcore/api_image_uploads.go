package agentcore

// Image archive upload: the browser streams a build context or a `docker save`
// archive straight to the agent.
//
//   POST   /v1/images/uploads                       init (approval docker.image.upload)
//   PUT    /v1/images/uploads/{id}/chunks/{index}   raw chunk, authenticated only
//   POST   /v1/images/uploads/{id}/complete         verify and publish to the inbox
//   DELETE /v1/images/uploads/{id}                  cancel, removes staged bytes
//
// The panel never holds the context. The approval is spent at init, because
// that metadata (kind, filename, size, hash) is what the session will enforce;
// the 128-bit session id authorises the chunk, complete and cancel calls, so no
// token is re-minted per 8 MiB slice. The final path is minted by the manager
// under state/images/inbox; build/load accept nothing else (imageManager
// .inboxFile).

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"saopanel/internal/core/uploadrepo"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

const (
	// apiPathImagesUploads is the collection. Its children mirror the file
	// upload surface so the browser transport and progress code can be shared.
	apiPathImagesUploads = apiPathImages + "/uploads"
)

func init() {
	writeToolMethod[apiToolDockerImageUpload] = http.MethodPost
}

// dockerImageUploader is the optional inbox-upload half of the Docker backend.
// It is separate from dockerManager so every route fake that only answers Do
// keeps compiling; production *agentDocker implements it.
type dockerImageUploader interface {
	ImageUploads() *imageUploadManager
}

// imageUploadBackend resolves the manager behind the optional interface and
// turns a backend without one into a 503 instead of a write outside the tree.
func (s *APIServer) imageUploadBackend(w http.ResponseWriter, rid string) (*imageUploadManager, bool) {
	mgr, ok := s.dockerBackend(w, rid)
	if !ok {
		return nil, false
	}
	uploader, ok := mgr.(dockerImageUploader)
	if !ok || uploader.ImageUploads() == nil {
		writeAPIError(w, http.StatusServiceUnavailable, protocol.CodeDockerUnavailable,
			"镜像收件目录未初始化", rid)
		return nil, false
	}
	return uploader.ImageUploads(), true
}

// routeImageUploads dispatches the whole collection and reports false for a
// path it does not own. routeImages calls it before the image-item catch-all,
// which is what keeps DELETE /v1/images/uploads/{id} from being read as an
// image reference.
func (s *APIServer) routeImageUploads(w http.ResponseWriter, r *http.Request, rid string) bool {
	if r.URL.Path == apiPathImagesUploads {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.runWrite(w, r, apiToolDockerImageUpload, rid, s.handleImageUploadInit)
		return true
	}
	rest, ok := strings.CutPrefix(r.URL.Path, apiPathImagesUploads+"/")
	if !ok || rest == "" {
		return false
	}
	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1:
		if r.Method != http.MethodDelete {
			writeMethodNotAllowed(w, rid, http.MethodDelete)
			return true
		}
		s.handleImageUploadCancel(w, r, rid, parts[0])
	case len(parts) == 2 && parts[1] == "complete":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, rid, http.MethodPost)
			return true
		}
		s.handleImageUploadComplete(w, r, rid, parts[0])
	case len(parts) == 3 && parts[1] == "chunks":
		if r.Method != http.MethodPut {
			writeMethodNotAllowed(w, rid, http.MethodPut)
			return true
		}
		s.handleImageUploadChunk(w, r, rid, parts[0], parts[2])
	default:
		return false
	}
	return true
}

// handleImageUploadInit answers POST /v1/images/uploads. The content length is
// metadata only; the archive never travels through this call.
func (s *APIServer) handleImageUploadInit(w http.ResponseWriter, r *http.Request, rid string) {
	up, ok := s.imageUploadBackend(w, rid)
	if !ok {
		return
	}
	var req agentapi.ImageUploadInitRequest
	if !decodeDockerJSON(w, r, rid, &req) {
		return
	}
	kind, err := normalizeImageUploadKind(req.Kind)
	if err != nil {
		writeAPIFieldError(w, rid, "kind", "kind must be build or load")
		return
	}
	if _, err := imageUploadFilename(kind, req.Filename); err != nil {
		writeAPIFieldError(w, rid, "filename", err.Error())
		return
	}
	if req.Size <= 0 {
		writeAPIFieldError(w, rid, "size", "size must be positive")
		return
	}
	if req.Size > up.maxBytes {
		writePayloadTooLarge(w, rid, "archive exceeds the 4 GiB image upload limit")
		return
	}
	sha, ok := normalizeUploadSHA(w, rid, req.SHA256)
	if !ok {
		return
	}
	sess, err := up.create(kind, req.Filename, req.Size, sha,
		strings.TrimSpace(r.Header.Get(apiApprovalJTIHeader)), apiLocalAdminActor)
	if err != nil {
		writeImageUploadCreateError(w, err, rid)
		return
	}
	w.Header().Set("Location", apiPathImagesUploads+"/"+sess.ID)
	writeAPIJSON(w, http.StatusCreated, agentapi.Envelope{
		OK: true,
		Data: agentapi.ImageUploadInitResult{
			UploadID: sess.ID, UploadURL: apiPathImagesUploads + "/" + sess.ID,
			Kind: sess.Kind, Filename: sess.Filename, Size: sess.Size,
			ChunkSize: sess.ChunkSize, Chunks: chunkCount(sess.Size, sess.ChunkSize),
			MaxBytes: up.maxBytes, ExpiresAt: sess.ExpiresAt,
		},
		RequestID: rid,
	})
}

func writeImageUploadCreateError(w http.ResponseWriter, err error, rid string) {
	switch {
	case errors.Is(err, errImageKind):
		writeAPIFieldError(w, rid, "kind", "kind must be build or load")
	case errors.Is(err, errImageFilename):
		writeAPIFieldError(w, rid, "filename", err.Error())
	case errors.Is(err, errImageEmpty):
		writeAPIFieldError(w, rid, "size", "size must be positive")
	case errors.Is(err, errImageTooLarge):
		writePayloadTooLarge(w, rid, "archive exceeds the 4 GiB image upload limit")
	default:
		writeUploadRepoError(w, err, rid)
	}
}

// handleImageUploadChunk answers PUT /v1/images/uploads/{id}/chunks/{index}.
// The body is copied straight into the staging file; nothing holds the chunk
// beyond one 256 KiB copy buffer.
func (s *APIServer) handleImageUploadChunk(w http.ResponseWriter, r *http.Request,
	rid, id, rawIndex string) {
	up, ok := s.imageUploadBackend(w, rid)
	if !ok {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	index, ok := parseUploadIndex(rawIndex)
	if !ok {
		writeAPIFieldError(w, rid, "index", "index must be a non-negative integer")
		return
	}
	extendUploadDeadlines(w, uploadChunkReadTimeout, uploadChunkReadTimeout)
	sess, received, err := up.appendChunk(id, index, r.Body)
	if err != nil {
		writeImageUploadChunkError(w, err, rid)
		return
	}
	total := chunkCount(sess.Size, sess.ChunkSize)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.UploadChunkResult{
			UploadID: sess.ID, Index: index, ReceivedBytes: received,
			ChunksReceived: receivedChunks(received, sess.Size, sess.ChunkSize),
			Chunks:         total, Complete: received == sess.Size,
		},
		RequestID: rid,
	})
}

func writeImageUploadChunkError(w http.ResponseWriter, err error, rid string) {
	switch {
	case errors.Is(err, uploadrepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
	case errors.Is(err, uploadrepo.ErrExpired):
		writeAPIError(w, http.StatusGone, codeUploadExpired, "the upload session has expired", rid)
	case errors.Is(err, uploadrepo.ErrConflict):
		writeAPIError(w, http.StatusConflict, codeUploadConflict,
			"the upload session is being committed or cancelled", rid)
	case errors.Is(err, errImageIndex):
		writeAPIFieldError(w, rid, "index", "index is outside this session")
	case errors.Is(err, errImageOutOfOrder):
		writeAPIError(w, http.StatusConflict, codeUploadOutOfOrder,
			"chunks must be sent in order", rid)
	case errors.Is(err, errImageChunkDup):
		writeAPIError(w, http.StatusConflict, codeUploadChunkDup,
			"the retried chunk differs from the received chunk", rid)
	case errors.Is(err, errChunkSize):
		writeAPIError(w, http.StatusUnprocessableEntity, codeUploadSizeMismatch,
			"chunk length does not match the length of this index", rid)
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal", "cannot store the chunk", rid)
	}
}

// handleImageUploadComplete verifies the declared size and hash, then publishes
// the archive under the inbox and answers the absolute path.
func (s *APIServer) handleImageUploadComplete(w http.ResponseWriter, r *http.Request, rid, id string) {
	up, ok := s.imageUploadBackend(w, rid)
	if !ok {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	extendUploadDeadlines(w, 0, uploadCompleteTimeout+uploadChunkReadTimeout)
	result, err := up.complete(id)
	if err != nil {
		writeImageUploadCommitError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: result, RequestID: rid,
	})
}

func writeImageUploadCommitError(w http.ResponseWriter, err error, rid string) {
	switch {
	case errors.Is(err, uploadrepo.ErrNotFound):
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
	case errors.Is(err, uploadrepo.ErrExpired):
		writeAPIError(w, http.StatusGone, codeUploadExpired, "the upload session has expired", rid)
	case errors.Is(err, uploadrepo.ErrConflict):
		writeAPIError(w, http.StatusConflict, codeUploadConflict,
			"the upload session is already committed or cancelled", rid)
	case errors.Is(err, errUploadIncomplete):
		writeAPIError(w, http.StatusConflict, codeUploadIncomplete,
			"the staged bytes are not the declared size", rid)
	case errors.Is(err, errUploadHashMismatch):
		writeAPIError(w, http.StatusUnprocessableEntity, codeUploadHashMismatch,
			"the staged bytes do not match the declared sha256", rid)
	case errors.Is(err, errImageFileExists):
		writeAPIError(w, http.StatusConflict, codeUploadConflict,
			"the inbox target already exists", rid)
	case errors.Is(err, os.ErrNotExist):
		writeAPIError(w, http.StatusConflict, codeUploadIncomplete,
			"the staged upload is no longer available", rid)
	default:
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot commit the image upload", rid)
	}
}

// handleImageUploadCancel answers DELETE /v1/images/uploads/{id}. It is
// stop-loss: discarding an uncommitted archive needs no approval.
func (s *APIServer) handleImageUploadCancel(w http.ResponseWriter, r *http.Request, rid, id string) {
	up, ok := s.imageUploadBackend(w, rid)
	if !ok {
		return
	}
	if !validUploadID(id) {
		writeAPIError(w, http.StatusNotFound, codeUploadNotFound, "no such upload session", rid)
		return
	}
	removed, err := up.cancel(id)
	if err != nil {
		if errors.Is(err, uploadrepo.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, codeUploadNotFound,
				"no such upload session", rid)
			return
		}
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"cannot cancel the image upload", rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.UploadCancelResult{
			UploadID: id, Cancelled: true, BytesRemoved: removed,
		},
		RequestID: rid,
	})
}
