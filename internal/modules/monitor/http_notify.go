package monitor

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/metrics"
)

func (m *Module) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	events, err := m.store.ListEvents(r.Context(), r.URL.Query().Get("status"),
		strings.TrimSpace(r.URL.Query().Get("node")), limit)
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "count": len(events)})
}

func (m *Module) handleAckEvent(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	ev, err := m.store.AckEvent(r.Context(), r.PathValue("id"), m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "monitor.alert.ack", Module: Name, Tool: "monitor.alert_ack",
		Actor: approval.ActorFrom(r.Context()),
		Extra: map[string]any{"event_id": ev.ID, "rule_id": ev.RuleID},
	})
	writeJSON(w, http.StatusOK, ev)
}

func (m *Module) handleCloseEvent(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	ev, err := m.store.CloseEvent(r.Context(), r.PathValue("id"), m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event: "monitor.alert.close", Module: Name, Tool: "monitor.alert_ack",
		Actor: approval.ActorFrom(r.Context()),
		Extra: map[string]any{"event_id": ev.ID, "rule_id": ev.RuleID},
	})
	m.markAlertClosed(ev.RuleID, ev.NodeID)
	writeJSON(w, http.StatusOK, ev)
}

func (m *Module) handleChannels(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	list, err := m.store.ListChannels(r.Context())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	views := channelViews(list)
	writeJSON(w, http.StatusOK, map[string]any{"channels": views, "count": len(views)})
}

func (m *Module) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	var in metrics.ChannelInput
	if err := decodeStrict(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
		return
	}
	ch, err := m.store.CreateChannel(r.Context(), in, m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditChannel(r, "monitor.channel.create", ch)
	writeJSON(w, http.StatusCreated, channelView(ch))
}

func (m *Module) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	var in metrics.ChannelInput
	if err := decodeStrict(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, codeBadRequest, err.Error())
		return
	}
	existing, err := m.store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	preserveChannelURL(&in, existing)
	ch, err := m.store.UpdateChannel(r.Context(), existing.ID, in, m.deps.Now().Unix())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditChannel(r, "monitor.channel.update", ch)
	writeJSON(w, http.StatusOK, channelView(ch))
}

func (m *Module) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	ch, err := m.store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	if confirm != ch.Name && confirm != ch.ID {
		writeError(w, http.StatusUnprocessableEntity, "monitor_confirm_invalid",
			"confirm 必须等于渠道名称")
		return
	}
	if err := m.store.DeleteChannel(r.Context(), ch.ID); err != nil {
		writeMonitorError(w, err)
		return
	}
	m.auditChannel(r, "monitor.channel.delete", ch)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": ch.ID})
}

func (m *Module) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	ch, err := m.store.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if err := m.channelTester().Test(ctx, ch); err != nil {
		writeError(w, http.StatusBadGateway, "monitor_webhook_failed",
			sanitizeChannelError(err, ch.URL))
		return
	}
	m.auditChannelTest(r.Context(), ch)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": ch.ID})
}

func (m *Module) auditChannel(r *http.Request, event string, ch metrics.Channel) {
	m.auditChannelCtx(r.Context(), event, ch)
}

func (m *Module) auditChannelCtx(ctx context.Context, event string, ch metrics.Channel) {
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Tool: "monitor.channel",
		Actor: approval.ActorFrom(ctx),
		Extra: map[string]any{
			"channel_id": ch.ID, "name": ch.Name, "kind": ch.Kind, "enabled": ch.Enabled,
		},
	})
}

func (m *Module) auditChannelTest(ctx context.Context, ch metrics.Channel) {
	audit.Emit(ctx, audit.Event{
		Event: "monitor.channel.test", Module: Name, Tool: "monitor.channel",
		Actor: approval.ActorFrom(ctx),
		Extra: map[string]any{"channel_id": ch.ID, "name": ch.Name},
	})
}
