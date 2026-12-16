package agentcore

import (
	"net/http"
	"os"
	"os/user"
	"strconv"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/pkg/agentapi"
)

const apiPathFilesChown = "/v1/files/chown"

// handleFileChown answers POST /v1/files/chown. Names are resolved on the node
// so the panel never needs host account state.
func (s *APIServer) handleFileChown(w http.ResponseWriter, r *http.Request, rid string) {
	if !s.fileWriteWired(w, rid) {
		return
	}
	var req agentapi.FileChownRequest
	if !decodeFileJSON(w, r, rid, &req) {
		return
	}
	if !checkBodyAbsPath(w, rid, "path", req.Path) {
		return
	}
	if strings.TrimSpace(req.User) == "" || strings.TrimSpace(req.Group) == "" {
		writeAPIFieldError(w, rid, "user", "user and group are required")
		return
	}
	u, err := user.Lookup(strings.TrimSpace(req.User))
	if err != nil {
		writeAPIFieldError(w, rid, "user", "no such user on this node")
		return
	}
	g, err := user.LookupGroup(strings.TrimSpace(req.Group))
	if err != nil {
		writeAPIFieldError(w, rid, "group", "no such group on this node")
		return
	}
	uid, err1 := strconv.Atoi(u.Uid)
	gid, err2 := strconv.Atoi(g.Gid)
	if err1 != nil || err2 != nil {
		writeAPIFieldError(w, rid, "user", "account id is not numeric")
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
		Tool: "files.chown", Actor: apiLocalAdminActor,
		Ops: []pipeline.Op{{Kind: pipeline.OpChown, Path: d.Path, UID: uid, GID: gid}},
	})
	if err != nil {
		writeFileOpError(w, err, rid)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{
		OK: true, Data: agentapi.FileChownResult{Path: d.Path, User: req.User, Group: req.Group, SnapshotID: res.SnapshotID}, RequestID: rid,
	})
}
