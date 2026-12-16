package agentcore

// P9-5 multi-delete. The single DELETE /v1/files?path= still moves one path to
// the trash. This endpoint exists for the Explorer's multi-selection and for
// the permanent branch: a permanent delete is the only irreversible file
// action left, so its confirmation is the literal DELETE and it runs through
// pipeline OpRemoveAll, which audits one row per path.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/trash"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFilesDeleteBatch = "/v1/files/delete"
	apiToolFilesDeleteBatch = "files.delete.batch"
	// permanentConfirm is the §4.7 phrase. It is deliberately not the base
	// name: a batch has no single name to echo.
	permanentConfirm = "DELETE"
)

type apiFileDeleteBatchRequest struct {
	Paths     []string `json:"paths"`
	Permanent bool     `json:"permanent"`
	Confirm   string   `json:"confirm"`
}

func init() { writeToolMethod[apiToolFilesDeleteBatch] = http.MethodPost }

// handleFileDeleteBatch answers POST /v1/files/delete.
func (s *APIServer) handleFileDeleteBatch(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileDeleteBatchRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if len(req.Paths) == 0 || len(req.Paths) > maxBatchPaths {
		writeAPIFieldError(w, rid, "paths", fmt.Sprintf("paths must contain 1-%d items", maxBatchPaths))
		return
	}
	if req.Permanent && strings.TrimSpace(req.Confirm) != permanentConfirm {
		writeAPIErrorDetails(w, http.StatusUnprocessableEntity, "confirm_required",
			`permanent delete requires confirm "DELETE"`, rid,
			map[string]any{"expected": permanentConfirm})
		return
	}
	result := apiFileTransferResult{Items: make([]apiFileTransferItem, 0, len(req.Paths))}
	for _, raw := range req.Paths {
		item := s.deleteOne(r.Context(), raw, req.Permanent)
		if item.OK {
			result.Succeeded++
		} else {
			result.Failed++
		}
		result.Items = append(result.Items, item)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: result, RequestID: rid})
}

// deleteOne applies policy and runs the trash or permanent branch. A failure is
// one item's failure; the rest of the selection still runs.
func (s *APIServer) deleteOne(ctx context.Context, raw string, permanent bool) apiFileTransferItem {
	item := apiFileTransferItem{Path: filepath.Clean(raw)}
	if !filepath.IsAbs(raw) || strings.ContainsRune(raw, 0) {
		item.Code, item.Error = "args_invalid", "path must be an absolute path"
		return item
	}
	d := s.pol.DecideCreate(raw, policy.ModeWrite)
	if !d.Allowed {
		item.Code, item.Error = "path_denied", d.Reason
		return item
	}
	if d.Path == "/" {
		item.Code, item.Error = "args_invalid", "the filesystem root cannot be deleted"
		return item
	}
	if _, err := os.Lstat(d.Path); err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	if permanent {
		return s.permanentDelete(ctx, d.Path)
	}
	return s.trashDelete(ctx, d.Path)
}

func (s *APIServer) permanentDelete(ctx context.Context, path string) apiFileTransferItem {
	item := apiFileTransferItem{Path: path}
	res, err := s.pipe.Run(ctx, pipeline.Request{
		Tool: "files.delete.permanent", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpRemoveAll, Path: path}},
	})
	if err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	item.OK, item.SnapshotID = true, res.SnapshotID
	return item
}

// trashDelete mirrors the single-path flow: fingerprint, pipeline move, then
// metadata. If the metadata cannot be written the payload is put back, exactly
// as the single delete does.
func (s *APIServer) trashDelete(ctx context.Context, path string) apiFileTransferItem {
	item := apiFileTransferItem{Path: path}
	sha, size, isDir, err := trash.Fingerprint(path)
	if err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	id, err := s.tr.NewID()
	if err != nil {
		item.Code, item.Error = "internal", "cannot allocate a trash entry"
		return item
	}
	payload := s.tr.Payload(id)
	res, err := s.pipe.Run(ctx, pipeline.Request{
		Tool: "files.delete", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpTrash, Path: path, Dest: payload}},
	})
	if err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	entry := trash.Entry{
		ID: id, OriginalPath: path, Size: size, Dir: isDir,
		SHA256: sha, Actor: apiLocalAdminActor,
	}
	if err := s.tr.WriteMeta(entry); err != nil {
		if !s.restoreTrashPayload(ctx, fileTrashTarget{path: path, payload: payload, id: id}) {
			s.log.Error("agent api: batch trash metadata failed and payload could not be restored",
				"id", id, "path", path, "err", err)
		}
		item.Code, item.Error = "internal", "failed to record the trash entry"
		return item
	}
	item.OK, item.SnapshotID, item.TrashID, item.Bytes = true, res.SnapshotID, id, size
	item.SHA256 = sha
	return item
}
