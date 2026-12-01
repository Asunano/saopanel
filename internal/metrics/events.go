package metrics

import (
	"context"
	"database/sql"
	"fmt"
)

// CreateEvent opens one alert episode.
func (s *Store) CreateEvent(ctx context.Context, ev Event) (Event, error) {
	if ev.ID == "" {
		ev.ID = NewID("alert")
	}
	if ev.Status == "" {
		ev.Status = "firing"
	}
	const q = `INSERT INTO sp_alert_events
		(id, rule_id, rule_name, node_id, metric, operator, threshold, value,
		 severity, status, message, started_at, updated_at, acknowledged_at, closed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	err := s.exec(ctx, q, ev.ID, ev.RuleID, ev.RuleName, ev.NodeID, ev.Metric,
		ev.Operator, ev.Threshold, ev.Value, ev.Severity, ev.Status, ev.Message,
		ev.StartedAt, ev.UpdatedAt, ev.AckedAt, ev.ClosedAt)
	return ev, err
}

// OpenEvent returns the newest firing/acknowledged event for a rule+node.
func (s *Store) OpenEvent(ctx context.Context, ruleID, nodeID string) (Event, bool, error) {
	const q = `SELECT id, rule_id, rule_name, node_id, metric, operator, threshold,
		value, severity, status, message, started_at, updated_at, acknowledged_at, closed_at
		FROM sp_alert_events
		WHERE rule_id=? AND node_id=? AND status IN ('firing','acknowledged')
		ORDER BY started_at DESC LIMIT 1`
	ev, err := scanEvent(s.db.QueryRowContext(ctx, q, ruleID, nodeID))
	if err == sql.ErrNoRows {
		return Event{}, false, nil
	}
	if err != nil {
		return Event{}, false, err
	}
	return ev, true, nil
}

// TouchEvent updates the latest value without creating a second notification.
func (s *Store) TouchEvent(ctx context.Context, id string, value float64, now int64) error {
	return s.exec(ctx,
		`UPDATE sp_alert_events SET value=?, updated_at=? WHERE id=?`,
		value, now, id)
}

// ResolveOpenEvent closes the open episode, if any. It returns the number of
// rows so the evaluator can log transitions only.
func (s *Store) ResolveOpenEvent(ctx context.Context, ruleID, nodeID string, now int64) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sp_alert_events SET status='resolved', closed_at=?, updated_at=?
		 WHERE rule_id=? AND node_id=? AND status IN ('firing','acknowledged')`,
		now, now, ruleID, nodeID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListEvents returns newest first with bounded filters.
func (s *Store) ListEvents(ctx context.Context, status, node string, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	q := `SELECT id, rule_id, rule_name, node_id, metric, operator, threshold,
		value, severity, status, message, started_at, updated_at, acknowledged_at, closed_at
		FROM sp_alert_events WHERE 1=1`
	args := make([]any, 0, 3)
	if status != "" && status != "all" {
		q += ` AND status=?`
		args = append(args, status)
	}
	if node != "" {
		q += ` AND node_id=?`
		args = append(args, node)
	}
	q += ` ORDER BY started_at DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Event, 0, 16)
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// AckEvent marks a firing event as acknowledged. Repeated ack is a no-op.
func (s *Store) AckEvent(ctx context.Context, id string, now int64) (Event, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sp_alert_events SET status='acknowledged', acknowledged_at=?, updated_at=?
		 WHERE id=? AND status='firing'`, now, now, id)
	if err != nil {
		return Event{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.GetEvent(ctx, id)
	}
	return s.GetEvent(ctx, id)
}

// CloseEvent closes an open event manually.
func (s *Store) CloseEvent(ctx context.Context, id string, now int64) (Event, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE sp_alert_events SET status='closed', closed_at=?, updated_at=?
		 WHERE id=? AND status IN ('firing','acknowledged')`, now, now, id)
	if err != nil {
		return Event{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return s.GetEvent(ctx, id)
	}
	return s.GetEvent(ctx, id)
}

func (s *Store) GetEvent(ctx context.Context, id string) (Event, error) {
	const q = `SELECT id, rule_id, rule_name, node_id, metric, operator, threshold,
		value, severity, status, message, started_at, updated_at, acknowledged_at, closed_at
		FROM sp_alert_events WHERE id=?`
	ev, err := scanEvent(s.db.QueryRowContext(ctx, q, id))
	if err == sql.ErrNoRows {
		return Event{}, coded("monitor_event_not_found", "告警事件不存在")
	}
	return ev, err
}

func scanEvent(row rowScanner) (Event, error) {
	var ev Event
	var acked, closed sql.NullInt64
	err := row.Scan(&ev.ID, &ev.RuleID, &ev.RuleName, &ev.NodeID, &ev.Metric,
		&ev.Operator, &ev.Threshold, &ev.Value, &ev.Severity, &ev.Status,
		&ev.Message, &ev.StartedAt, &ev.UpdatedAt, &acked, &closed)
	if err != nil {
		return Event{}, err
	}
	if acked.Valid {
		ev.AckedAt = acked.Int64
	}
	if closed.Valid {
		ev.ClosedAt = closed.Int64
	}
	return ev, nil
}

func eventMessage(rule Rule, node string, value float64) string {
	return fmt.Sprintf("%s：节点 %s 的 %s 当前 %.2f，条件 %s %.2f 持续 %d 秒",
		rule.Name, node, rule.Metric, value, rule.Operator, rule.Threshold, rule.DurationSec)
}
