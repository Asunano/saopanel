package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/nodehub"
	"saopanel/internal/metrics"
	"saopanel/pkg/protocol"
)

const (
	codeAdminRequired = "monitor_admin_required"
	codeBadRequest    = "monitor_request_invalid"
	codeUnavailable   = "monitor_unavailable"
	codeInternal      = "monitor_internal"
)

type overviewResponse struct {
	metrics.Overview
	Nodes []nodehub.NodeView `json:"nodes"`
	Count int                `json:"count"`
}

func (m *Module) handleOverview(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	out, err := m.buildOverview(r.Context())
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) overview(r *http.Request) (overviewResponse, error) {
	return m.buildOverview(r.Context())
}

func (m *Module) buildOverview(ctx context.Context) (overviewResponse, error) {
	open, err := m.store.CountOpenEvents(ctx)
	if err != nil {
		return overviewResponse{}, err
	}
	rules, err := m.store.CountEnabledRules(ctx)
	if err != nil {
		return overviewResponse{}, err
	}
	latest, err := m.store.Latest(ctx)
	if err != nil {
		return overviewResponse{}, err
	}
	nodes := m.listNodes()
	out := overviewResponse{
		Overview: metrics.Overview{
			OpenEvents: open, EnabledRules: rules, LatestSample: latest, RetentionDays: 7,
		},
		Nodes: make([]nodehub.NodeView, 0, len(nodes)), Count: len(nodes),
	}
	for _, node := range nodes {
		out.Nodes = append(out.Nodes, node)
	}
	return out, nil
}

func (m *Module) handleHistory(w http.ResponseWriter, r *http.Request) {
	if !monitorAdmin(w, r) {
		return
	}
	if err := m.ready(); err != nil {
		writeMonitorError(w, err)
		return
	}
	out, err := m.queryHistory(r.Context(), r.URL.Query().Get("node"),
		r.URL.Query().Get("range"), r.URL.Query().Get("step"))
	if err != nil {
		writeMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (m *Module) queryHistory(ctx context.Context, nodeRaw, rangeRaw, stepRaw string) (metrics.History, error) {
	label, window, err := parseRange(rangeRaw)
	if err != nil {
		return metrics.History{}, err
	}
	step, err := parseStep(stepRaw, window)
	if err != nil {
		return metrics.History{}, err
	}
	node := strings.TrimSpace(nodeRaw)
	if node == "" {
		nodes := m.listNodes()
		if len(nodes) > 0 {
			node = nodes[0].ID
		}
	}
	now := m.deps.Now().UTC()
	from := now.Add(-window)
	out := metrics.History{
		Node: node, Range: label, StepSec: step,
		From: from.Unix(), To: now.Unix(), Points: []metrics.Point{},
	}
	if node == "" {
		return out, nil
	}
	points, err := m.store.History(ctx, node, out.From, out.To, step)
	if err != nil {
		return out, err
	}
	if len(points) == 0 {
		points = m.historyFromRing(node, from)
	}
	out.Points = points
	out.Count = len(points)
	return out, nil
}

func (m *Module) historyFromRing(node string, since time.Time) []metrics.Point {
	m.mu.RLock()
	lister := m.nodes
	m.mu.RUnlock()
	hist, ok := lister.(interface {
		HistorySince(string, time.Time) []protocol.Snapshot
	})
	if !ok {
		return nil
	}
	snapshots := hist.HistorySince(node, since)
	out := make([]metrics.Point, 0, len(snapshots))
	for _, snap := range snapshots {
		if snap.TakenAt > 0 {
			out = append(out, metrics.PointFromSnapshot(snap))
		}
	}
	return out
}

func parseRange(raw string) (string, time.Duration, error) {
	switch strings.TrimSpace(raw) {
	case "", "1h":
		return "1h", time.Hour, nil
	case "24h":
		return "24h", 24 * time.Hour, nil
	case "7d":
		return "7d", 7 * 24 * time.Hour, nil
	default:
		return "", 0, metrics.CodeError(codeBadRequest, "range 必须是 1h/24h/7d")
	}
}

func parseStep(raw string, window time.Duration) (int, error) {
	if raw == "" || raw == "auto" {
		step := int(window / (240 * time.Second))
		if step < 30 {
			step = 30
		}
		step -= step % 30
		if step > 3600 {
			step = 3600
		}
		return step, nil
	}
	step, err := strconv.Atoi(raw)
	if err != nil || step < 30 || step > 86400 {
		return 0, metrics.CodeError(codeBadRequest, "step 必须是 30..86400 秒或 auto")
	}
	return step, nil
}

func monitorAdmin(w http.ResponseWriter, r *http.Request) bool {
	if approval.RoleFrom(r.Context()) == "admin" {
		return true
	}
	writeError(w, http.StatusForbidden, codeAdminRequired, "administrator role required")
	return false
}

func decodeStrict(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("请求包含多余 JSON 值")
		}
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeMonitorError(w http.ResponseWriter, err error) {
	code := metrics.CodeOf(err)
	if code == "" {
		code = codeInternal
	}
	status := http.StatusInternalServerError
	switch code {
	case codeAdminRequired:
		status = http.StatusForbidden
	case codeBadRequest, "monitor_rule_invalid", "monitor_channel_invalid",
		"monitor_confirm_invalid":
		status = http.StatusUnprocessableEntity
	case "monitor_rule_not_found", "monitor_event_not_found", "monitor_channel_not_found":
		status = http.StatusNotFound
	case codeUnavailable, "monitor_webhook_failed":
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, code, err.Error())
}
