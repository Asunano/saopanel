package agentcore

// Properties: one stat with owner names and the raw symlink target. It is a
// read, so it needs no approval. Lstat is deliberate: the property sheet must
// describe the link the operator selected, not silently the target.

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strconv"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/policy"
	"saopanel/pkg/agentapi"
)

const apiPathFilesProperties = "/v1/files/properties"

// handleFileProperties answers GET /v1/files/properties?path=.
func (s *APIServer) handleFileProperties(w http.ResponseWriter, r *http.Request, rid string) {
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
	logical := filepath.Clean(path)
	info, err := os.Lstat(logical)
	if err != nil {
		writeFileAPIError(w, err, rid)
		return
	}
	props := agentapi.FileProperties{
		FileEntry: newFileEntry(logical, info.Name(), info),
		Type:      fileTypeName(info),
	}
	props.Owner, props.Group = fileOwnerNames(props.UID, props.GID)
	props.Readable = pol.Decide(logical, policy.ModeRead).Allowed
	props.Writable = pol.Decide(logical, policy.ModeWrite).Allowed
	props.Executable = info.Mode().Perm()&0o111 != 0 && !info.IsDir()
	s.auditSensitiveRead(r.Context(), rid, logical, props.Sensitive)
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: props, RequestID: rid})
}

// fileTypeName is the Explorer's type column / property-sheet label.
func fileTypeName(info fs.FileInfo) string {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return "symlink"
	case info.IsDir():
		return "directory"
	case info.Mode().IsRegular():
		return "file"
	case info.Mode()&os.ModeNamedPipe != 0:
		return "fifo"
	case info.Mode()&os.ModeSocket != 0:
		return "socket"
	case info.Mode()&os.ModeDevice != 0:
		return "device"
	default:
		return "other"
	}
}

// fileOwnerNames resolves ids best-effort. A container without the account
// database still shows the numeric ids it read from the inode.
func fileOwnerNames(uid, gid uint32) (string, string) {
	owner := strconv.FormatUint(uint64(uid), 10)
	group := strconv.FormatUint(uint64(gid), 10)
	if u, err := user.LookupId(owner); err == nil {
		owner = u.Username
	}
	if g, err := user.LookupGroupId(group); err == nil {
		group = g.Name
	}
	return owner, group
}

// auditSensitiveRead records a credential-looking read once. The access is
// allowed; the row is what "audit sensitive file access" means in §3.6.4.
func (s *APIServer) auditSensitiveRead(ctx context.Context, rid, path string, sensitive bool) {
	if !sensitive {
		return
	}
	audit.Emit(ctx, audit.Event{
		Event: "files.sensitive_read", Tool: "files.read", Actor: apiLocalAdminActor,
		Path: path, RequestID: rid, Extra: map[string]any{"access": "allowed"},
	})
}
