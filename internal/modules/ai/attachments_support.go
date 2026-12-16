package ai

// Support code of the attachment routes: node resolution, row lookup, the
// fail-closed gates and the small normalisers. Split from attachments_http.go so
// both files stay inside the architecture budget.

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/ai/attachments"
	"saopanel/internal/core/approval"
)

// attachmentNode validates the requested node or resolves the home node.
func (m *Module) attachmentNode(w http.ResponseWriter, r *http.Request, requested string) (string, bool) {
	if m.deps.Nodes == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node_hub_unavailable", "节点列表还没有接线")
		return "", false
	}
	target := strings.TrimSpace(requested)
	var home string
	for _, n := range m.deps.Nodes.List() {
		if n.Home {
			home = n.ID
		}
		if target != "" && n.ID == target {
			if n.Status != "online" {
				writeJSONError(w, http.StatusConflict, "node_offline", "节点 "+target+" 当前离线")
				return "", false
			}
			return n.ID, true
		}
	}
	if target != "" {
		writeJSONError(w, http.StatusNotFound, "node_not_found", "没有这个节点："+target)
		return "", false
	}
	if home == "" {
		writeJSONError(w, http.StatusConflict, "node_required", "没有默认节点；请先选择上传节点")
		return "", false
	}
	if !m.nodeOnline(home) {
		writeJSONError(w, http.StatusConflict, "node_offline", "默认节点 "+home+" 当前离线")
		return "", false
	}
	return home, true
}

// nodeOnline reports whether the roster says nodeID is connected.
func (m *Module) nodeOnline(nodeID string) bool {
	for _, n := range m.deps.Nodes.List() {
		if n.ID == nodeID && n.Status == "online" {
			return true
		}
	}
	return false
}

// uploadingAttachment loads the row named by the path and checks it still owns
// an upload session.
func (m *Module) uploadingAttachment(w http.ResponseWriter, r *http.Request) (attachments.Attachment, bool) {
	row, ok := m.attachmentByID(w, r)
	if !ok {
		return attachments.Attachment{}, false
	}
	if row.Status != attachments.StatusUploading || row.UploadID == "" {
		writeJSONError(w, http.StatusConflict, "attachment_not_uploading", "这个附件没有进行中的上传")
		return attachments.Attachment{}, false
	}
	return row, true
}

func (m *Module) attachmentByID(w http.ResponseWriter, r *http.Request) (attachments.Attachment, bool) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !attachments.ValidID(id) {
		writeJSONError(w, http.StatusNotFound, "attachment_not_found", "没有这个附件")
		return attachments.Attachment{}, false
	}
	row, err := m.attach.Get(r.Context(), id)
	if errors.Is(err, attachments.ErrNotFound) {
		writeJSONError(w, http.StatusNotFound, "attachment_not_found", "没有这个附件")
		return attachments.Attachment{}, false
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_read_failed", err.Error())
		return attachments.Attachment{}, false
	}
	return row, true
}

// attachmentsReady is the fail-closed gate of every attachment route.
func (m *Module) attachmentsReady(w http.ResponseWriter) bool {
	if m.attach == nil || !m.attach.Ready() {
		writeJSONError(w, http.StatusServiceUnavailable, "attachments_unavailable", "附件存储还没有接线")
		return false
	}
	if m.deps.Link == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "agent_link_unavailable", "节点调用还没有接线")
		return false
	}
	return true
}

// attachmentMeta normalises the declared name/type/size.
func attachmentMeta(name, mimeType string, size int64) (string, string, error) {
	name = strings.TrimSpace(name)
	mimeType = strings.TrimSpace(mimeType)
	switch {
	case name == "":
		return "", "", errors.New("filename is required")
	case len([]rune(name)) > 255:
		return "", "", errors.New("filename is too long")
	case strings.ContainsRune(name, 0):
		return "", "", errors.New("filename contains NUL")
	case size < 0:
		return "", "", errors.New("size must not be negative")
	case size > attachments.MaxSize:
		return "", "", errors.New("附件超过 8 GiB 上限")
	case len(mimeType) > 200:
		return "", "", errors.New("mime is too long")
	}
	return name, mimeType, nil
}

// newAttachmentID mints "att_" + 16 random hex bytes. The panel names the
// directory so the row exists before the first byte moves.
func newAttachmentID() (string, error) {
	b, err := randBytes(16)
	if err != nil {
		return "", err
	}
	return "att_" + hex.EncodeToString(b), nil
}

// chunkIndex validates a chunk index from the path.
func chunkIndex(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 9 {
		return "", false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return "", false
	}
	return strconv.Itoa(n), true
}

// attachmentActor is the audit identity of the panel administrator.
func attachmentActor(r *http.Request) string {
	if role := approval.RoleFrom(r.Context()); role != "" {
		return "panel:" + role
	}
	return "panel:admin"
}

// nowMillis is the panel clock used for expiry rows.
func (m *Module) nowMillis() int64 { return time.Now().UTC().UnixMilli() }

// mustJSON marshals a payload that cannot fail (plain structs of strings/ints).
func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return raw
}
