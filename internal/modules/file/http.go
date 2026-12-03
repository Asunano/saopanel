package file

// Streaming endpoints. They exist because invoke is capped at 1MB and parses
// JSON: a 1GB upload must never become a []byte in the panel's heap.

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"

	"golang.org/x/sys/unix"
)

// MaxUpload is the per-file default from 05 §M1-B (2GB).
const MaxUpload = int64(2) << 30

func (m *Module) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /roots", m.roots)
	mux.HandleFunc("GET /download", m.download)
	mux.HandleFunc("POST /upload", m.upload)
	mux.HandleFunc("POST /chmod", m.chmodHTTP)
	mux.HandleFunc("POST /chown", m.chownHTTP)
	mux.HandleFunc("POST /compress", m.compressHTTP)
	mux.HandleFunc("POST /extract", m.extractHTTP)
	mux.HandleFunc("GET /trash", m.trashListHTTP)
	mux.HandleFunc("POST /trash/restore", m.trashRestoreHTTP)
	mux.HandleFunc("POST /trash/purge", m.trashPurgeHTTP)
	return mux
}

// fileRoot is one entry of the roots list: where the page may browse, which
// ring the path belongs to, and whether new entries may be created there.
type fileRoot struct {
	Path  string `json:"path"`
	Zone  string `json:"zone"`
	Write bool   `json:"write"`
}

// roots answers "where may the file page look" from the live policy. It takes
// no input on purpose: the client never names a directory to probe, so the
// endpoint cannot be used to test arbitrary paths beyond what policy already
// publishes. Managed and workspace rings are both listed; the system ring is
// not, because nothing there is writable and the page is a write tool.
func (m *Module) roots(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if m.deps.Policy == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("file_not_wired", "file module is not wired to a policy"))
		return
	}
	seen := make(map[string]bool)
	out := make([]fileRoot, 0)
	for _, zone := range []policy.Zone{policy.ZoneManaged, policy.ZoneWorkspace} {
		for _, root := range m.deps.Policy.Roots(zone) {
			if seen[root] {
				continue
			}
			seen[root] = true
			out = append(out, fileRoot{Path: root, Zone: string(zone), Write: m.writable(root)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "roots": out})
}

// writable probes a synthetic child rather than the root itself: an
// auto-enrolled directory may not exist yet, and Decide would then answer
// "unresolvable_parent" for a tree the operator is allowed to create files in.
// The probe name carries no dot component, so the dot-entry rule cannot mask
// the answer. Nothing is created: DecideCreate only classifies.
func (m *Module) writable(root string) bool {
	probe := filepath.Join(root, "saopanel-write-probe")
	return m.deps.Policy.DecideCreate(probe, policy.ModeWrite).Allowed && processCanWrite(root)
}

// processCanWrite closes the gap between "policy allows this ring" and "the
// panel user can actually create here". /opt/saopanel/apps is policy-managed
// but root-owned for the agent; without this probe the file page offered a
// new-folder button and then failed with EROFS. Walk up to the nearest
// existing parent for auto-enrolled roots that do not exist yet.
func processCanWrite(path string) bool {
	p := filepath.Clean(path)
	if _, err := os.Stat(p); err == nil {
		// An existing root's own mode is authoritative: a writable parent
		// cannot let the panel create entries inside a 0555 directory.
		return unix.Access(p, unix.W_OK) == nil
	}
	for {
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
		if _, err := os.Stat(p); err == nil {
			return unix.Access(p, unix.W_OK) == nil
		}
	}
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if m.deps.Policy == nil {
		http.Error(w, "file module is not wired", http.StatusServiceUnavailable)
		return
	}
	path := r.URL.Query().Get("path")
	f, err := m.deps.Policy.Open(path, policy.ModeRead)
	if err != nil {
		writeFileError(w, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		writeFileError(w, &toolError{code: "args_invalid", msg: "not a regular file"})
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": info.Name(),
	}))
	// ServeContent streams, supports ranges and sets Content-Length; the file
	// never lands in memory.
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func (m *Module) upload(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeFileError(w, err)
		return
	}
	if m.deps.Approvals == nil {
		writeFileError(w, &toolError{code: "file_not_wired", msg: "approvals are not wired"})
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		writeFileError(w, &toolError{code: "args_invalid", msg: "path is required"})
		return
	}
	nonce := r.URL.Query().Get("approval")
	args, _ := json.Marshal(map[string]string{"path": path})
	appr, err := m.deps.Approvals.Consume(r.Context(), nonce, "file.upload", approval.HashArgs("file.upload", args))
	if err != nil {
		writeFileError(w, err)
		return
	}

	// The server's ReadTimeout (30s) is right for JSON calls and wrong for a
	// 1GB upload on a home uplink: extend the deadline for this request only.
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(2 * time.Hour)); err != nil &&
		!errors.Is(err, http.ErrNotSupported) {
		writeFileError(w, err)
		return
	}
	// Cap before reading a byte: MaxBytesReader fails the read at the limit, so
	// the pipeline sees an error and rolls back instead of filling the disk.
	body := http.MaxBytesReader(w, r.Body, MaxUpload)
	res, err := m.deps.Pipeline.Run(r.Context(), pipeline.Request{
		Tool: "file.upload", Actor: actorFrom(r.Context()), ApprovalID: appr.ID,
		Ops: []pipeline.Op{{Kind: pipeline.OpWrite, Path: path, Reader: body}},
	})
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": map[string]any{
		"path": path, "bytes": res.Bytes, "sha256": res.SHA256, "snapshot_id": res.SnapshotID,
	}})
}

// requireAdmin keeps every streaming endpoint on the same role gate as the
// page. Authenticated is not enough: policy roots cover managed data, so a
// viewer must not be able to read, upload, or download through a guessed path.
func requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeJSON(w, http.StatusForbidden, errorBody("file_admin_required", "administrator role required"))
	return false
}

func writeFileError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	code := "internal"
	var denied *policy.DeniedError
	var coded interface{ Code() string }
	switch {
	case errors.As(err, &denied):
		status, code = http.StatusForbidden, denied.Code()
	case errors.As(err, &coded):
		code = coded.Code()
		switch code {
		case approval.CodeExpired:
			status = http.StatusConflict
		case approval.CodeRequired:
			status = http.StatusForbidden
		case "args_invalid", "extract_invalid":
			status = http.StatusUnprocessableEntity
		case "trash_target_exists", "extract_target_exists":
			status = http.StatusConflict
		case "trash_not_found":
			status = http.StatusNotFound
		}
	case errors.Is(err, pipeline.ErrBadOp):
		status, code = http.StatusUnprocessableEntity, "args_invalid"
	case errors.Is(err, pipeline.ErrVerify), errors.Is(err, pipeline.ErrRollback), errors.Is(err, pipeline.ErrNoRollback):
		status, code = http.StatusConflict, "verify_failed"
	default:
		if errors.Is(err, context.Canceled) {
			status, code = http.StatusRequestTimeout, "canceled"
		}
	}
	writeJSON(w, status, map[string]any{"ok": false, "error": map[string]string{"code": code, "msg": err.Error()}})
}

func errorBody(code, msg string) map[string]any {
	return map[string]any{"ok": false, "error": map[string]string{"code": code, "msg": msg}}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
