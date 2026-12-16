package agentcore

// P9-5: create an empty file. It is the Explorer's "New file" action; an
// existing path is a 409, never a silent truncation, and the create goes
// through the pipeline so it is snapshotted and audited like every other write.

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

const (
	apiPathFilesTouch = "/v1/files/touch"
	apiToolFilesTouch = "files.touch"
)

type apiFileTouchRequest struct {
	Path string `json:"path"`
	Mode string `json:"mode,omitempty"`
}

type apiFileTouchResult struct {
	Path       string `json:"path"`
	SnapshotID string `json:"snapshot_id"`
}

func init() { writeToolMethod[apiToolFilesTouch] = http.MethodPost }

// handleFileTouch answers POST /v1/files/touch.
func (s *APIServer) handleFileTouch(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req apiFileTouchRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return
	}
	path, mode, ok := s.prepareTouchTarget(w, rid, &req)
	if !ok {
		return
	}
	res, err := s.pipe.Run(r.Context(), pipeline.Request{
		Tool: "files.touch", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{inheritOwner(pipeline.Op{
			Kind: pipeline.OpWrite, Path: path, Data: []byte{}, Mode: mode,
		}, path)},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: apiFileTouchResult{Path: path, SnapshotID: res.SnapshotID},
		RequestID: rid,
	})
}

// prepareTouchTarget validates the mode and refuses an existing path. The
// existence check is the Explorer contract: New file over an existing name
// must ask, not truncate.
func (s *APIServer) prepareTouchTarget(w http.ResponseWriter, rid string,
	req *apiFileTouchRequest) (string, os.FileMode, bool) {
	mode, _, err := parseFileMode(req.Mode, 0o644)
	if err != nil {
		writeAPIFieldError(w, rid, "mode", err.Error())
		return "", 0, false
	}
	d := s.pol.DecideCreate(req.Path, policy.ModeWrite)
	if !d.Allowed {
		writePolicyDenied(w, rid, d.Reason)
		return "", 0, false
	}
	if filepath.Clean(d.Path) == "/" {
		writeAPIFieldError(w, rid, "path", "path must name a file, not the root")
		return "", 0, false
	}
	if _, statErr := os.Lstat(d.Path); statErr == nil {
		writeAPIErrorDetails(w, http.StatusConflict, "path_exists",
			"path already exists", rid, map[string]any{"path": d.Path})
		return "", 0, false
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		writeFileOpError(w, statErr, rid)
		return "", 0, false
	}
	return d.Path, mode, true
}
