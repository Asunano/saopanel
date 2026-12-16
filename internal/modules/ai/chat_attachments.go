package ai

// Chat attachment resolution (P9-6 §3.7.5).
//
// A turn carries attachment ids, never bytes. Before the stream opens this file
// checks that every id exists, finished uploading, belongs to this conversation
// and lives on the node the turn is pinned to. A mismatch is a JSON 409 the
// browser can explain, not a mid-turn tool failure on a path that does not exist
// on the selected machine.

import (
	"errors"
	"net/http"
	"strings"

	"saopanel/internal/ai/attachments"
	ailp "saopanel/internal/ai/loop"
)

// maxTurnAttachments bounds one message. More files than this is a batch job,
// and the model's context is charged for every path.
const maxTurnAttachments = 8

// resolveTurnAttachments validates attachment ids for one turn. It returns the
// effective session id (an attachment upload may have minted it) and the loop's
// path references.
func (m *Module) resolveTurnAttachments(w http.ResponseWriter, r *http.Request,
	session, nodeID string, ids []string) ([]ailp.TurnAttachment, string, bool) {
	ids = dedupeIDs(ids)
	if len(ids) == 0 {
		return nil, session, true
	}
	if m.attach == nil || !m.attach.Ready() {
		writeJSONError(w, http.StatusServiceUnavailable, "attachments_unavailable", "附件存储还没有接线")
		return nil, session, false
	}
	if len(ids) > maxTurnAttachments {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid",
			"一条消息最多携带 8 个附件")
		return nil, session, false
	}
	expectedNode := nodeID
	if strings.TrimSpace(expectedNode) == "" {
		expectedNode = m.homeNodeID()
	}
	out := make([]ailp.TurnAttachment, 0, len(ids))
	for _, id := range ids {
		row, ok := m.turnAttachment(w, r, id, session, expectedNode)
		if !ok {
			return nil, session, false
		}
		session = row.SessionID
		out = append(out, ailp.TurnAttachment{
			ID: row.ID, Node: row.NodeID, Name: row.Filename, Mime: row.Mime,
			Path: row.StoragePath, Size: row.Size,
		})
	}
	return out, session, true
}

// turnAttachment checks one row against the turn's conversation and node.
func (m *Module) turnAttachment(w http.ResponseWriter, r *http.Request, id, session, nodeID string) (attachments.Attachment, bool) {
	row, err := m.attach.Get(r.Context(), id)
	switch {
	case errors.Is(err, attachments.ErrNotFound):
		writeJSONError(w, http.StatusUnprocessableEntity, "attachment_not_found", "附件不存在或已过期")
		return row, false
	case err != nil:
		writeJSONError(w, http.StatusInternalServerError, "attachment_read_failed", err.Error())
		return row, false
	}
	if row.Status != attachments.StatusReady {
		writeJSONError(w, http.StatusConflict, "attachment_not_ready", "附件还没有上传完成")
		return row, false
	}
	if session != "" && row.SessionID != session {
		writeJSONError(w, http.StatusConflict, "attachment_session_mismatch", "附件属于另一个会话")
		return row, false
	}
	if row.NodeID != nodeID {
		writeJSONError(w, http.StatusConflict, "attachment_node_mismatch",
			"附件上传在节点 "+row.NodeID+"，本轮执行节点是 "+nodeID+"；请切回上传节点或重新上传")
		return row, false
	}
	if strings.TrimSpace(row.StoragePath) == "" {
		writeJSONError(w, http.StatusConflict, "attachment_path_missing", "附件缺少节点路径")
		return row, false
	}
	return row, true
}

// homeNodeID is the roster's home node, or "" when none is set. It relies on the
// same NodeLister turnContext validated, so a nil roster is "" here and the loop
// answers node_required for the tool call.
func (m *Module) homeNodeID() string {
	if m.deps.Nodes == nil {
		return ""
	}
	for _, n := range m.deps.Nodes.List() {
		if n.Home {
			return n.ID
		}
	}
	return ""
}

// dedupeIDs trims and drops repeats while keeping the browser's order.
func dedupeIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
