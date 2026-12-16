package agentcore

// P9-5 copy: single file or tree. It left api_files_write_ops.go when the
// Explorer's directory support pushed that file over the 400-line budget; the
// handler shape is unchanged.

import (
	"io/fs"
	"net/http"
	"os"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

// handleFileCopy answers POST /v1/files/copy. A body with Paths is the batch
// paste; single copy now accepts a directory because Explorer copies trees.
func (s *APIServer) handleFileCopy(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileTransferRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if len(req.Paths) > 0 {
		s.runBatchTransfer(w, r, rid, req, false)
		return
	}
	src, dst, info, ok := s.prepareCopyPair(w, rid, req)
	if !ok {
		return
	}
	kind := pipeline.OpCopyTree
	if info.Mode().IsRegular() {
		kind = pipeline.OpCopy
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.copy", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{Kind: kind, Path: src, Dest: dst}, dst)},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true,
		Data: agentapi.FileCopyResult{
			Path: src, Dest: dst, SHA256: res.SHA256, Bytes: res.Bytes,
			SnapshotID: res.SnapshotID,
		},
		RequestID: rid,
	})
}

// prepareCopyPair applies the pair policy and returns the source metadata so
// the caller picks the file or tree primitive.
func (s *APIServer) prepareCopyPair(w http.ResponseWriter, rid string,
	req apiFileTransferRequest) (string, string, fs.FileInfo, bool) {
	pair := agentapi.FilePathPair{Path: req.Path, Dest: req.Dest}
	src, dst, ok := s.preparePathPair(w, rid, pair, false)
	if !ok {
		return "", "", nil, false
	}
	info, err := os.Lstat(src)
	if err != nil {
		writeFileOpError(w, err, rid)
		return "", "", nil, false
	}
	if policy.WithinRoot(dst, src) && info.IsDir() {
		writeAPIFieldError(w, rid, "dest", "dest must not live inside the source")
		return "", "", nil, false
	}
	return src, dst, info, true
}
