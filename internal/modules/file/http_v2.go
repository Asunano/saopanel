package file

// JSON endpoints for the v2 operations. They mirror the AI tools: the raw
// request body is the tool argument object, so the approval minted for
// {tool, args} hashes identically here without a re-marshal that could change
// key order or escaping.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"saopanel/internal/core/approval"
)

const maxFileArgs = 64 << 10

func readJSONArgs(w http.ResponseWriter, r *http.Request) (json.RawMessage, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFileArgs))
	if err != nil {
		writeFileError(w, &toolError{code: "args_invalid", msg: "request body is too large"})
		return nil, false
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		writeFileError(w, &toolError{code: "args_invalid", msg: "invalid JSON body"})
		return nil, false
	}
	return compact.Bytes(), true
}

func decodeArgs(raw json.RawMessage, dst any) error {
	if err := json.Unmarshal(raw, dst); err != nil {
		return &toolError{code: "args_invalid", msg: "invalid request arguments"}
	}
	return nil
}

func (m *Module) consumeApproval(w http.ResponseWriter, r *http.Request, tool string, raw json.RawMessage) (approval.Approval, bool) {
	if m.deps.Approvals == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody("file_not_wired", "approvals are not wired"))
		return approval.Approval{}, false
	}
	a, err := m.deps.Approvals.Consume(r.Context(), r.URL.Query().Get("approval"), tool, approval.HashArgs(tool, raw))
	if err != nil {
		writeFileError(w, err)
		return approval.Approval{}, false
	}
	return a, true
}

func respond(w http.ResponseWriter, data any, err error) {
	if err != nil {
		writeFileError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": data})
}

func (m *Module) chmodHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a chmodArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.chmod", raw)
	if !ok {
		return
	}
	out, err := m.chmod(approval.WithID(r.Context(), appr.ID), a)
	respond(w, out, err)
}

func (m *Module) chownHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a chownArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.chown", raw)
	if !ok {
		return
	}
	out, err := m.chown(approval.WithID(r.Context(), appr.ID), a)
	respond(w, out, err)
}

func (m *Module) compressHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a compressArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.compress", raw)
	if !ok {
		return
	}
	out, err := m.compress(approval.WithID(r.Context(), appr.ID), a)
	respond(w, out, err)
}

func (m *Module) extractHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a extractArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.extract", raw)
	if !ok {
		return
	}
	out, err := m.extract(approval.WithID(r.Context(), appr.ID), a)
	respond(w, out, err)
}

func (m *Module) trashListHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	out, err := m.trashList(r.Context())
	respond(w, out, err)
}

func (m *Module) trashRestoreHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a trashIDArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.trash_restore", raw)
	if !ok {
		return
	}
	out, err := m.restoreFromTrash(approval.WithID(r.Context(), appr.ID), a.ID)
	respond(w, out, err)
}

func (m *Module) trashPurgeHTTP(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	raw, ok := readJSONArgs(w, r)
	if !ok {
		return
	}
	var a trashPurgeArgs
	if err := decodeArgs(raw, &a); err != nil {
		writeFileError(w, err)
		return
	}
	appr, ok := m.consumeApproval(w, r, "file.trash_purge", raw)
	if !ok {
		return
	}
	out, err := m.purgeTrash(approval.WithID(r.Context(), appr.ID), a.ID, a.All)
	respond(w, out, err)
}
