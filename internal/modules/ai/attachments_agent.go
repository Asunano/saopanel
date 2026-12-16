package ai

// The panel -> node transport of the attachment routes, plus the expiry sweep.
//
// One helper converts the BFF answer into either the agent's data bytes or an
// *agentlink.Failure, so every attachment handler maps a node refusal the same
// way the chat broker maps a tool refusal.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"saopanel/internal/ai/agentlink"
	"saopanel/internal/core/audit"
)

// attachmentSweepEvery is the TTL sweep cadence. An expired attachment is disk
// the operator forgot; an hour is soon enough to reclaim it.
const attachmentSweepEvery = time.Hour

// attachmentSweepLimit bounds one pass, so a backlog never turns one tick into
// a long node call chain.
const attachmentSweepLimit = 50

// attachmentSweepGrace is how long an expired row survives after its node
// delete kept failing (a node removed from the panel). The row is then dropped
// without the file: the alternative is an index that grows forever.
const attachmentSweepGrace = 30 * 24 * time.Hour

// callAgent performs one node call and returns the envelope's data bytes.
func (m *Module) callAgent(ctx context.Context, nodeID string, req agentlink.Request) (json.RawMessage, error) {
	resp, err := m.agentRequest(ctx, nodeID, req)
	if err != nil {
		return nil, err
	}
	return decodeAgentData(resp)
}

// agentRequest performs one node call and returns the raw answer.
func (m *Module) agentRequest(ctx context.Context, nodeID string, req agentlink.Request) (agentlink.Response, error) {
	if m.deps.Link == nil {
		return agentlink.Response{}, &agentlink.Failure{Status: http.StatusServiceUnavailable,
			Code: "agent_link_unavailable", Msg: "面板没有接线节点调用"}
	}
	resp, err := m.deps.Link.Do(ctx, nodeID, req)
	if err != nil {
		return resp, transportFailure(err)
	}
	if resp.Status >= http.StatusBadRequest {
		return resp, envelopeFailure(resp)
	}
	return resp, nil
}

// decodeAgentData reads the shared {ok,data,error} envelope.
func decodeAgentData(resp agentlink.Response) (json.RawMessage, error) {
	var env struct {
		OK    bool             `json:"ok"`
		Data  json.RawMessage  `json:"data"`
		Error *agentErrorShape `json:"error"`
	}
	if err := json.Unmarshal(resp.Body, &env); err != nil {
		return nil, &agentlink.Failure{Status: resp.Status, Code: "agent_bad_response",
			Msg: "节点返回了无法解析的响应"}
	}
	if !env.OK && env.Error != nil {
		return nil, &agentlink.Failure{Status: resp.Status, Code: env.Error.Code, Msg: env.Error.Message}
	}
	if len(env.Data) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return env.Data, nil
}

// agentErrorShape is the agent's error object, duplicated here to avoid making
// the whole pkg/agentapi envelope the module's wire contract.
type agentErrorShape struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// envelopeFailure extracts the agent's code/message from a non-2xx answer.
func envelopeFailure(resp agentlink.Response) error {
	var env struct {
		Error *agentErrorShape `json:"error"`
	}
	_ = json.Unmarshal(resp.Body, &env)
	if env.Error != nil && env.Error.Code != "" {
		return &agentlink.Failure{Status: resp.Status, Code: env.Error.Code, Msg: env.Error.Message}
	}
	return &agentlink.Failure{Status: resp.Status, Code: "agent_error",
		Msg: fmt.Sprintf("节点返回 HTTP %d", resp.Status)}
}

// transportFailure wraps a link error that never reached the node.
func transportFailure(err error) error {
	var failure *agentlink.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return &agentlink.Failure{Status: http.StatusBadGateway,
		Code: "agent_api_unavailable", Msg: err.Error()}
}

// writeAgentError maps one node failure onto the browser envelope.
func writeAgentError(w http.ResponseWriter, err error) {
	var failure *agentlink.Failure
	if !errors.As(err, &failure) {
		writeJSONError(w, http.StatusBadGateway, "agent_error", err.Error())
		return
	}
	status := failure.Status
	if status < 400 {
		status = http.StatusBadGateway
	}
	writeJSONError(w, status, failure.Code, failure.Msg)
}

// copyAgentAnswer passes the node's status and JSON body through unchanged.
func copyAgentAnswer(w http.ResponseWriter, resp agentlink.Response) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

// randBytes is crypto/rand with the call site's error wording.
func randBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

// attachmentLoop is the TTL sweep: delete expired attachments from their node,
// then the row. A failing node keeps the row until the grace deadline, so a
// temporary outage does not silently orphan bytes.
func (m *Module) attachmentLoop() {
	tick := time.NewTicker(attachmentSweepEvery)
	defer tick.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-tick.C:
			m.sweepExpiredAttachments()
		}
	}
}

// sweepExpiredAttachments deletes one bounded batch of expired rows.
func (m *Module) sweepExpiredAttachments() {
	if m.attach == nil || m.deps.Link == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	list, err := m.attach.Expired(ctx, attachmentSweepLimit)
	if err != nil {
		m.log().Warn("ai attachment sweep: list failed", "err", err)
		return
	}
	for _, row := range list {
		if err := m.deleteAttachment(ctx, row); err == nil {
			audit.Emit(ctx, audit.Event{Event: "ai.attachment.expire", Module: Name,
				SessionID: row.SessionID, Extra: map[string]any{
					"attachment_id": row.ID, "node_id": row.NodeID, "bytes": row.Size,
				}})
			continue
		}
		if row.ExpiresAt > 0 && time.Now().UnixMilli()-row.ExpiresAt > attachmentSweepGrace.Milliseconds() {
			if delErr := m.attach.Delete(ctx, row.ID); delErr != nil {
				m.log().Warn("ai attachment sweep: row delete failed", "id", row.ID, "err", delErr)
			}
			audit.Emit(ctx, audit.Event{Event: "ai.attachment.expire", Module: Name,
				SessionID: row.SessionID, Extra: map[string]any{
					"attachment_id": row.ID, "node_id": row.NodeID, "orphan": true,
				}})
		}
	}
}
