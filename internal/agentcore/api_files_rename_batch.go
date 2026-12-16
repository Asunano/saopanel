package agentcore

// P9-5 batch rename. Explorer's multi-rename is a list of {path,name} pairs;
// each name is re-joined to its original parent, so a name containing a slash
// is rejected instead of moving the file somewhere else.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

func (s *APIServer) runBatchRename(w http.ResponseWriter, r *http.Request, rid string, items []agentapi.FileRename) {
	if len(items) > maxBatchPaths {
		writeAPIFieldError(w, rid, "items", fmt.Sprintf("items must contain at most %d entries", maxBatchPaths))
		return
	}
	result := apiFileTransferResult{Items: make([]apiFileTransferItem, 0, len(items))}
	for _, it := range items {
		item := s.renameOne(r, it)
		if item.OK {
			result.Succeeded++
		} else {
			result.Failed++
		}
		result.Items = append(result.Items, item)
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: result, RequestID: rid})
}

// renameOne validates the new base name, applies the no-clobber rule and runs
// one rename through the pipeline.
func (s *APIServer) renameOne(r *http.Request, it agentapi.FileRename) apiFileTransferItem {
	item := apiFileTransferItem{Path: filepath.Clean(it.Path)}
	name := strings.TrimSpace(it.Name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") {
		item.Code, item.Error = "args_invalid", "name must be one path component"
		return item
	}
	if !filepath.IsAbs(it.Path) {
		item.Code, item.Error = "args_invalid", "path must be an absolute path"
		return item
	}
	src := s.pol.DecideCreate(it.Path, policy.ModeWrite)
	if !src.Allowed {
		item.Code, item.Error = "path_denied", src.Reason
		return item
	}
	dstPath := filepath.Join(filepath.Dir(src.Path), name)
	dst := s.pol.DecideCreate(dstPath, policy.ModeWrite)
	if !dst.Allowed {
		item.Code, item.Error = "path_denied", dst.Reason
		return item
	}
	item.Dest = dst.Path
	if filepath.Clean(dst.Path) == filepath.Clean(src.Path) {
		item.OK = true
		return item
	}
	if _, err := os.Lstat(dst.Path); err == nil {
		item.Code, item.Error = "dest_exists", "destination already exists"
		return item
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.rename", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpRename, Path: src.Path, Dest: dst.Path}},
	})
	if err != nil {
		item.Code, item.Error = fileOpCode(err), fileOpMessage(err)
		return item
	}
	item.OK, item.SnapshotID = true, res.SnapshotID
	return item
}
