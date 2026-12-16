package ai

// POST /chat and POST /approve (03 §12.2): the HTTP face of the turn loop.
//
// The module owns the two endpoints and nothing else: preconditions here, the
// loop in internal/ai/loop, the transport in sse. Because the module owns them,
// ai.enabled=false removes them exactly like the menu entry.
//
// This file is package ai, so it may not import internal/api — hence the emit
// adapter below and the sse package living in core.
//
// The SSE response is in chat_stream.go and the transcript rebuild in
// chat_history.go; this file owns the two endpoints and their preconditions.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/ai/client"
	ailp "saopanel/internal/ai/loop"
	"saopanel/internal/core/nodehub"
	"saopanel/pkg/protocol"
)

const (
	// maxBody bounds the chat body: prose, history and attachment ids (P9-6).
	// Files never travel here — they are uploaded through /api/ai/attachments and
	// referenced by id — so this bound is a conversation limit, not a file one.
	maxBody = 1 << 20
	// historyMaxMessages and historyMaxChars bound the history rebuilt from the
	// saved transcript. It is wider than the browser's prose-only 24 messages
	// (tool exchanges are the point) and far below the loop's context budget,
	// which trims again for the provider.
	historyMaxMessages = 48
	historyMaxChars    = 64 << 10
	// historyToolOutputMax caps one rebuilt tool result. The loop truncates at
	// 8 KiB; a transcript saved by the browser may carry more.
	historyToolOutputMax = 8 << 10
)

type chatRequest struct {
	Message  string           `json:"message"`
	Messages []client.Message `json:"messages,omitempty"`
	// AttachmentIDs names the files uploaded for this turn. The bytes stay on
	// the pinned node; the loop receives their absolute paths, never base64.
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
	SessionID     string   `json:"session_id,omitempty"`
	// NodeID pins this turn to one node. Empty keeps the legacy "most recently
	// active node" behaviour; a non-empty value is validated before the stream
	// opens so the browser sees 404/409 instead of a mid-turn tool failure.
	NodeID string `json:"node_id,omitempty"`
	// AccessMode overrides the conversation's saved mode for this turn
	// (read|workspace|full). Empty uses the stored mode, then workspace.
	AccessMode string `json:"access_mode,omitempty"`
	// ApprovalMode is plan|ask (empty = plan, the default).
	ApprovalMode string `json:"approval_mode,omitempty"`
}

type approveRequest struct {
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
	// Scope is "turn" (plan grant) or "call" (this call only). Empty = call.
	Scope string `json:"scope,omitempty"`
}

// handleChat validates, then streams one turn.
func (m *Module) handleChat(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) {
		return
	}
	var body chatRequest
	if !decode(w, r, &body) {
		return
	}
	if body.Message == "" && len(body.Messages) == 0 {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "message is required")
		return
	}
	if raw := strings.TrimSpace(body.AccessMode); raw != "" && !validAccessMode(raw) {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid",
			"access_mode must be read, workspace or full")
		return
	}
	if raw := strings.TrimSpace(body.ApprovalMode); raw != "" && !validApprovalMode(raw) {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid",
			"approval_mode must be plan or ask")
		return
	}
	ctx, ok := m.turnContext(w, r, body.NodeID)
	if !ok {
		return
	}
	// The attachments may have minted the conversation already (an upload before
	// the first message), so resolve them before inventing a second id.
	attachments, session, ok := m.resolveTurnAttachments(w, r, body.SessionID, body.NodeID, body.AttachmentIDs)
	if !ok {
		return
	}
	if session == "" {
		session = newSessionID()
	}
	// Reserve the conversation before the stream opens: a second tab gets a
	// plain 409 instead of a 200 stream whose frames interleave with the first
	// turn (F-05).
	ctx, release, ok := m.lockSession(ctx, w, session)
	if !ok {
		return
	}
	defer release()
	accessMode := m.turnAccessMode(body.SessionID, session, body.AccessMode)
	in := ailp.TurnInput{
		Message:      body.Message,
		History:      m.turnHistory(session, body.Message, body.Messages),
		Attachments:  attachments,
		AccessMode:   accessMode,
		ApprovalMode: body.ApprovalMode,
	}
	draft := m.chatDraft(session, body.Messages, body.Message, accessMode)
	// Publish the resolved session before the stream writes its status line:
	// the browser learns it on the response itself instead of waiting for the
	// final done frame, so a reload mid-answer can rejoin the conversation.
	w.Header().Set("X-AI-Session", session)
	m.stream(w, r.WithContext(ctx), session, draft, func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error) {
		return m.deps.Loop.Turn(ctx, session, in, emit)
	})
}

// lockSession takes the per-session execution lock the loop also uses. The
// returned context tells the loop the lock is already held, so it does not try
// to take it twice. A loop without the method (a test stub, an older build)
// keeps working without the pre-check; the loop still serialises itself.
func (m *Module) lockSession(ctx context.Context, w http.ResponseWriter, session string) (context.Context, func(), bool) {
	locker, ok := m.deps.Loop.(interface {
		TryLockSession(string) (func(), bool)
	})
	if !ok {
		return ctx, func() {}, true
	}
	release, held := locker.TryLockSession(session)
	if !held {
		writeJSONError(w, http.StatusConflict, ailp.CodeTurnInProgress,
			"这个会话正在回答上一条消息，请等它结束或先停止")
		return nil, nil, false
	}
	return ailp.WithHeldSessionLock(ctx, session), release, true
}

// turnHistory rebuilds the provider-facing conversation from the saved
// transcript. The browser only sends prose (24 messages, 16 KiB), so trusting
// it made a rebuilt session forget every tool it had already run and repeat the
// same inventory (T-2). The browser's copy is used only when the server has no
// record of the conversation.
func (m *Module) turnHistory(session, message string, browser []client.Message) []client.Message {
	if msgs := m.serverHistory(session); len(msgs) > 0 {
		return dropTrailingUser(msgs, message)
	}
	return browser
}

// serverHistory reads and rebuilds the stored transcript.
func (m *Module) serverHistory(session string) []client.Message {
	if m.deps.History == nil || session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conv, err := m.deps.History.Get(ctx, session)
	if err != nil || len(conv.Items) == 0 {
		return nil
	}
	return historyMessages(conv.Items, historyMaxMessages, historyMaxChars)
}

// chatDraft seeds the live transcript from the stored one, so a new turn keeps
// the tool cards the browser's prose-only history would have truncated (F-08).
func (m *Module) chatDraft(session string, history []client.Message, user string, accessModes ...string) *turnDraft {
	var d *turnDraft
	if stored := m.draftFromStore(session); stored != nil {
		stored.appendUser(user)
		d = stored
	} else {
		d = m.newTurnDraft(session, history, user)
	}
	// The draft saves the row while the turn runs: it must carry the effective
	// mode, or the first flush after a read-mode request would persist the
	// column default instead of the operator's pick.
	if len(accessModes) > 0 && accessModes[0] != "" {
		d.accessMode = accessModes[0]
	}
	return d
}

// turnAccessMode resolves the effective mode for one chat request: explicit
// body value, then the saved conversation, then the workspace default.
func (m *Module) turnAccessMode(bodySession, session, raw string) string {
	if value := strings.ToLower(strings.TrimSpace(raw)); value != "" {
		return value
	}
	id := session
	if id == "" {
		id = bodySession
	}
	if id != "" && m.deps.History != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if conv, err := m.deps.History.Get(ctx, id); err == nil {
			if value := strings.ToLower(strings.TrimSpace(conv.AccessMode)); validAccessMode(value) {
				return value
			}
		}
	}
	return "workspace"
}

func validAccessMode(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "read", "workspace", "full":
		return true
	}
	return false
}

func validApprovalMode(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "plan", "ask":
		return true
	}
	return false
}

// dropTrailingUser removes the stored copy of the message that just arrived: a
// retry after an interrupted turn would otherwise send the same user message
// twice and the model would see a duplicate question.
func dropTrailingUser(msgs []client.Message, message string) []client.Message {
	text := strings.TrimSpace(message)
	if text == "" || len(msgs) == 0 {
		return msgs
	}
	if last := msgs[len(msgs)-1]; last.Role == "user" && strings.TrimSpace(last.Content) == text {
		return msgs[:len(msgs)-1]
	}
	return msgs
}

// turnContext validates an explicit node selector and binds it to the turn.
// The check happens before SSE headers so an unknown or offline node is a
// normal JSON error the browser can classify.
func (m *Module) turnContext(w http.ResponseWriter, r *http.Request, raw string) (context.Context, bool) {
	if raw == "" {
		return r.Context(), true
	}
	id, err := protocol.NormalizeNodeID(raw)
	if err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "node_id: "+err.Error())
		return nil, false
	}
	if m.deps.Nodes == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "node_hub_unavailable",
			"the node hub is not wired; remove node_id to use the most recent node")
		return nil, false
	}
	for _, n := range m.deps.Nodes.List() {
		if n.ID != id {
			continue
		}
		if n.Status != "online" {
			writeJSONError(w, http.StatusConflict, protocol.CodeNodeOffline,
				"node "+id+" is offline")
			return nil, false
		}
		return nodehub.WithNodeID(r.Context(), id), true
	}
	writeJSONError(w, http.StatusNotFound, protocol.CodeNodeNotFound, "no such node: "+id)
	return nil, false
}

// handleApprove resumes the session waiting on one approval.
func (m *Module) handleApprove(w http.ResponseWriter, r *http.Request) {
	if !m.ready(w) {
		return
	}
	var body approveRequest
	if !decode(w, r, &body) {
		return
	}
	if body.ApprovalID == "" {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "approval_id is required")
		return
	}
	decision := strings.ToLower(strings.TrimSpace(body.Decision))
	if decision != "approve" && decision != "deny" {
		writeJSONError(w, http.StatusUnprocessableEntity, "invalid_decision",
			"decision must be approve or deny")
		return
	}
	scope := strings.ToLower(strings.TrimSpace(body.Scope))
	if scope == "" {
		scope = "call"
	}
	if scope != "call" && scope != "turn" {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid",
			"scope must be turn or call")
		return
	}
	ctx := r.Context()
	var draft *turnDraft
	if sessions, ok := m.deps.Loop.(interface {
		SessionForApproval(string) (string, bool)
	}); ok {
		if session, found := sessions.SessionForApproval(body.ApprovalID); found {
			// Same reservation as /chat: the second click on 批准 must be a 409,
			// not a second executor for one nonce (C-1).
			lockedCtx, release, ok := m.lockSession(ctx, w, session)
			if !ok {
				return
			}
			defer release()
			ctx = lockedCtx
			draft = m.resumeDraft(session)
			// The continuation belongs to the waiting conversation; tell the
			// browser which one before the stream opens.
			w.Header().Set("X-AI-Session", session)
		}
	}
	m.stream(w, r.WithContext(ctx), "", draft, func(ctx context.Context, emit ailp.Emitter) (ailp.TurnResult, error) {
		return m.deps.Loop.Resume(ctx, body.ApprovalID, decision, scope, emit)
	})
}

// resumeDraft seeds the live transcript from the last saved row so an approval
// continuation is just as reload-safe as the original turn.
func (m *Module) resumeDraft(session string) *turnDraft {
	if d := m.draftFromStore(session); d != nil {
		return d
	}
	return m.newTurnDraftFromItems(session, nil)
}

// ready enforces the two preconditions: the layer must be usable at all.
func (m *Module) ready(w http.ResponseWriter) bool {
	if m.deps.Unavailable != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "ai_unavailable",
			"the assistant is enabled but not usable: "+m.deps.Unavailable.Error())
		return false
	}
	if m.deps.Loop == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "ai_unavailable",
			"the assistant is enabled but its orchestrator is not wired")
		return false
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	if err := dec.Decode(dst); err != nil {
		writeJSONError(w, http.StatusUnprocessableEntity, "args_invalid", "body is not valid JSON: "+err.Error())
		return false
	}
	return true
}

// classifyLoopError maps a loop failure to a wire code for the log line; the
// stream itself already carried the error event.
func classifyLoopError(err error) (string, string, bool) {
	var ce *client.Error
	if errors.As(err, &ce) {
		return ce.Code, ce.Msg, ce.Retryable
	}
	var coded *ailp.CodedError
	if errors.As(err, &coded) {
		return coded.Code, coded.Msg, false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ailp.CodeTurnTimeout, "the turn timed out", false
	}
	return "turn_failed", err.Error(), false
}

func writeJSONError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": code, "msg": msg}})
}

func newSessionID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "sess_unknown"
	}
	return "sess_" + hex.EncodeToString(b[:])
}
