package ai

// HTTP face of P9-6 chat attachments (plan §3.7.5).
//
// The panel keeps the metadata row and never the bytes. Init asks the pinned
// node to create the attachment directory and a chunked upload session; chunks
// are streamed straight through to the node; complete only records the verified
// hash. A chat turn then carries attachment ids, not base64.
//
// Every route is admin-gated. Init and the destructive delete spend an agent
// approval token minted by the BFF link; chunk/complete are authorised by the
// upload session the init created, exactly like the file upload routes.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/ai/attachments"
	"saopanel/internal/core/audit"
	"saopanel/pkg/agentapi"
)

const (
	// attachmentInitTimeout covers policy, mkdir and the session insert on the
	// node; no bytes move in this call.
	attachmentInitTimeout = 2 * time.Minute
	// attachmentChunkTimeout is one 8 MiB chunk on a slow uplink.
	attachmentChunkTimeout = 10 * time.Minute
	// attachmentCompleteTimeout covers the node's hash and pipeline copy.
	attachmentCompleteTimeout = 30 * time.Minute
	// attachmentCallTimeout bounds the metadata calls (delete/cancel).
	attachmentCallTimeout = 30 * time.Second
)

type attachmentInitRequest struct {
	SessionID string `json:"session_id,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
	Filename  string `json:"filename"`
	Mime      string `json:"mime,omitempty"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256,omitempty"`
}

// handleAttachmentInit creates the row and the node-side directory.
func (m *Module) handleAttachmentInit(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.attachmentsReady(w) {
		return
	}
	var body attachmentInitRequest
	if !decode(w, r, &body) {
		return
	}
	req, ok := m.attachmentRequest(w, r, &body)
	if !ok {
		return
	}
	if err := m.attach.Create(r.Context(), req.row); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_create_failed", err.Error())
		return
	}
	res, ok := m.createNodeAttachment(w, r, req.row.NodeID, req.row.SessionID,
		req.row.ID, req.row.Filename, req.row.Mime, body, req.row.ExpiresAt)
	if !ok {
		_ = m.attach.Delete(r.Context(), req.row.ID)
		return
	}
	if err := m.attach.Bind(r.Context(), req.row.ID, res.Path, res.UploadID); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_bind_failed", err.Error())
		return
	}
	row := req.row
	row.StoragePath, row.UploadID = res.Path, res.UploadID
	audit.Emit(r.Context(), audit.Event{Event: "ai.attachment.init", Module: Name,
		SessionID: row.SessionID, Extra: map[string]any{
			"attachment_id": row.ID, "node_id": row.NodeID, "bytes": row.Size,
		}})
	writeJSON(w, http.StatusCreated, map[string]any{
		"session_id": row.SessionID,
		"attachment": row,
		"upload_id":  res.UploadID,
		"chunk_size": res.ChunkSize,
		"chunks":     res.Chunks,
	})
}

// attachmentRequest validates the metadata and builds the row an init binds.
// It runs before any write, so a bad filename or an offline node never leaves
// a row behind.
type attachmentRequest struct {
	row attachments.Attachment
}

func (m *Module) attachmentRequest(w http.ResponseWriter, r *http.Request,
	body *attachmentInitRequest) (attachmentRequest, bool) {
	session := strings.TrimSpace(body.SessionID)
	if session == "" {
		session = newSessionID()
	}
	if !attachments.ValidSessionID(session) {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "session_id is not a valid conversation id")
		return attachmentRequest{}, false
	}
	nodeID, ok := m.attachmentNode(w, r, body.NodeID)
	if !ok {
		return attachmentRequest{}, false
	}
	filename, mimeType, err := attachmentMeta(body.Filename, body.Mime, body.Size)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", err.Error())
		return attachmentRequest{}, false
	}
	id, err := newAttachmentID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_id_failed", "无法生成附件 id")
		return attachmentRequest{}, false
	}
	return attachmentRequest{row: attachments.Attachment{
		ID: id, SessionID: session, NodeID: nodeID, Filename: filename, Mime: mimeType,
		Size: body.Size, SHA256: strings.ToLower(strings.TrimSpace(body.SHA256)),
		Status:    attachments.StatusUploading,
		ExpiresAt: m.nowMillis() + attachments.DefaultTTL.Milliseconds(),
		CreatedBy: attachmentActor(r),
	}}, true
}

// createNodeAttachment asks the node to create the directory and upload
// session. A failure maps the agent's verdict onto the panel's envelope.
func (m *Module) createNodeAttachment(w http.ResponseWriter, r *http.Request, nodeID,
	session, id, filename, mimeType string, body attachmentInitRequest, expires int64) (agentapi.AttachmentInitResult, bool) {
	var res agentapi.AttachmentInitResult
	payload := agentapi.AttachmentInitRequest{
		SessionID: session, AttachmentID: id, Filename: filename, Mime: mimeType,
		Size: body.Size, SHA256: strings.ToLower(strings.TrimSpace(body.SHA256)),
		ExpiresAt: time.UnixMilli(expires).UTC().Format(time.RFC3339),
	}
	raw, err := m.callAgent(r.Context(), nodeID,
		agentlink.Request{Method: http.MethodPost, Path: "/v1/ai/attachments",
			BodyBytes: mustJSON(payload),
			Approval:  &agentlink.Approval{Tool: "ai.attachment.upload", Risk: "write", Actor: "ai"},
			Timeout:   attachmentInitTimeout})
	if err != nil {
		writeAgentError(w, err)
		return res, false
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.UploadID == "" {
		writeJSONError(w, http.StatusBadGateway, "agent_bad_response", "节点返回的附件会话不可用")
		return res, false
	}
	return res, true
}

// handleAttachmentChunk streams one chunk to the pinned node.
func (m *Module) handleAttachmentChunk(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.attachmentsReady(w) {
		return
	}
	index, ok := chunkIndex(r.PathValue("index"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "attachment_not_found", "分片索引不合法")
		return
	}
	row, ok := m.uploadingAttachment(w, r)
	if !ok {
		return
	}
	resp, err := m.agentRequest(r.Context(), row.NodeID, agentlink.Request{
		Method: http.MethodPut,
		Path:   "/v1/files/uploads/" + row.UploadID + "/chunks/" + index,
		Body:   r.Body, Timeout: attachmentChunkTimeout,
	})
	if err != nil {
		writeAgentError(w, err)
		return
	}
	copyAgentAnswer(w, resp)
}

// handleAttachmentComplete commits the session and promotes the row to ready.
func (m *Module) handleAttachmentComplete(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.attachmentsReady(w) {
		return
	}
	row, ok := m.attachmentByID(w, r)
	if !ok {
		return
	}
	// A complete whose 200 was lost is retried by the browser; the row already
	// ready is the answer, not a 409 the operator would read as a failure.
	if row.Status == attachments.StatusReady {
		writeJSON(w, http.StatusOK, map[string]any{"attachment": row})
		return
	}
	if row.UploadID == "" {
		writeJSONError(w, http.StatusConflict, "attachment_not_uploading", "这个附件没有进行中的上传")
		return
	}
	resp, err := m.agentRequest(r.Context(), row.NodeID, agentlink.Request{
		Method:    http.MethodPost,
		Path:      "/v1/files/uploads/" + row.UploadID + "/complete",
		BodyBytes: []byte{}, Timeout: attachmentCompleteTimeout,
	})
	if err != nil {
		writeAgentError(w, err)
		return
	}
	data, err := decodeAgentData(resp)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	var result agentapi.FileWriteResult
	if err := json.Unmarshal(data, &result); err != nil || result.SHA256 == "" {
		writeJSONError(w, http.StatusBadGateway, "agent_bad_response", "节点没有返回附件校验结果")
		return
	}
	if err := m.attach.Complete(r.Context(), row.ID, result.Bytes, result.SHA256); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_complete_failed", err.Error())
		return
	}
	row.Status, row.Size, row.SHA256, row.UploadID = attachments.StatusReady, result.Bytes, result.SHA256, ""
	audit.Emit(r.Context(), audit.Event{Event: "ai.attachment.complete", Module: Name,
		SessionID: row.SessionID, Extra: map[string]any{
			"attachment_id": row.ID, "node_id": row.NodeID, "bytes": result.Bytes,
		}})
	writeJSON(w, http.StatusOK, map[string]any{"attachment": row})
}

// handleAttachmentDelete removes the node directory, then the row. A node
// failure keeps the row so the delete is retryable instead of orphaning bytes.
func (m *Module) handleAttachmentDelete(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.attachmentsReady(w) {
		return
	}
	row, ok := m.attachmentByID(w, r)
	if !ok {
		return
	}
	if err := m.deleteAttachment(r.Context(), row); err != nil {
		writeAgentError(w, err)
		return
	}
	audit.Emit(r.Context(), audit.Event{Event: "ai.attachment.delete", Module: Name,
		SessionID: row.SessionID, Extra: map[string]any{
			"attachment_id": row.ID, "node_id": row.NodeID, "bytes": row.Size,
		}})
	w.WriteHeader(http.StatusNoContent)
}

// deleteAttachment cancels an open session, removes the node directory and the
// row. It is the one place a row disappears, so the TTL sweep and the
// conversation delete share it.
func (m *Module) deleteAttachment(ctx context.Context, row attachments.Attachment) error {
	if row.UploadID != "" {
		// A session whose transfer stopped holds staging space until its TTL;
		// cancelling is stop-loss and spends no approval.
		_, _ = m.agentRequest(ctx, row.NodeID, agentlink.Request{
			Method: http.MethodDelete, Path: "/v1/files/uploads/" + row.UploadID,
			Timeout: attachmentCallTimeout,
		})
	}
	_, err := m.agentRequest(ctx, row.NodeID, agentlink.Request{
		Method:   http.MethodDelete,
		Path:     "/v1/ai/attachments/" + row.SessionID + "/" + row.ID,
		Approval: &agentlink.Approval{Tool: "ai.attachment.delete", Risk: "write", Actor: "ai"},
		Timeout:  attachmentCallTimeout,
	})
	if err != nil {
		var failure *agentlink.Failure
		if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
			err = nil // already gone on the node
		}
	}
	if err != nil {
		return err
	}
	return m.attach.Delete(ctx, row.ID)
}

// handleConversationAttachments lists one conversation's files.
func (m *Module) handleConversationAttachments(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(w, r) || !m.attachmentsReady(w) {
		return
	}
	session := strings.TrimSpace(r.PathValue("id"))
	if !attachments.ValidSessionID(session) {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "会话 id 不合法")
		return
	}
	list, err := m.attach.ListBySession(r.Context(), session)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "attachment_list_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"attachments": list})
}

// deleteSessionAttachments removes every attachment of one conversation. A
// node failure is logged and audited but never blocks deleting the transcript:
// the row goes with the conversation, and the TTL sweep is the backstop for an
// offline node's bytes.
func (m *Module) deleteSessionAttachments(ctx context.Context, sessionID string) int {
	if m.attach == nil || !m.attach.Ready() {
		return 0
	}
	list, err := m.attach.ListBySession(ctx, sessionID)
	if err != nil {
		m.log().Warn("ai attachment cleanup: list failed", "session", sessionID, "err", err)
		return 0
	}
	removed := 0
	for _, row := range list {
		if err := m.deleteAttachment(ctx, row); err != nil {
			m.log().Warn("ai attachment cleanup: node delete failed", "id", row.ID, "err", err)
			if delErr := m.attach.Delete(ctx, row.ID); delErr != nil {
				m.log().Warn("ai attachment cleanup: row delete failed", "id", row.ID, "err", delErr)
				continue
			}
			audit.Emit(ctx, audit.Event{Event: "ai.attachment.delete", Module: Name,
				SessionID: sessionID, Extra: map[string]any{
					"attachment_id": row.ID, "node_id": row.NodeID, "orphan": true,
				}})
			removed++
			continue
		}
		removed++
	}
	return removed
}
