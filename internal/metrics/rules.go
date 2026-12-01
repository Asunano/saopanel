package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

func (s *Store) ListRules(ctx context.Context) ([]Rule, error) {
	const q = `SELECT id, name, node_id, metric, operator, threshold, duration_sec,
		severity, channel_ids, enabled, created_at, updated_at
		FROM sp_alert_rules ORDER BY name ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Rule, 0, 8)
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rule)
	}
	return out, rows.Err()
}

// ListEnabledRules is the evaluator's query.
func (s *Store) ListEnabledRules(ctx context.Context) ([]Rule, error) {
	rules, err := s.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	out := rules[:0]
	for _, rule := range rules {
		if rule.Enabled {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (s *Store) GetRule(ctx context.Context, id string) (Rule, error) {
	const q = `SELECT id, name, node_id, metric, operator, threshold, duration_sec,
		severity, channel_ids, enabled, created_at, updated_at
		FROM sp_alert_rules WHERE id=?`
	row := s.db.QueryRowContext(ctx, q, id)
	rule, err := scanRule(row)
	if err == sql.ErrNoRows {
		return Rule{}, coded("monitor_rule_not_found", "告警规则不存在")
	}
	return rule, err
}

func (s *Store) CreateRule(ctx context.Context, in RuleInput, now int64) (Rule, error) {
	if err := NormalizeRuleInput(&in); err != nil {
		return Rule{}, err
	}
	rule := Rule{
		ID: NewID("rule"), Name: in.Name, NodeID: in.NodeID, Metric: in.Metric,
		Operator: in.Operator, Threshold: in.Threshold, DurationSec: in.DurationSec,
		Severity: in.Severity, ChannelIDs: in.ChannelIDs,
		Enabled: enabledOr(in.Enabled, true), CreatedAt: now, UpdatedAt: now,
	}
	channels, _ := json.Marshal(rule.ChannelIDs)
	const q = `INSERT INTO sp_alert_rules
		(id, name, node_id, metric, operator, threshold, duration_sec, severity,
		 channel_ids, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	err := s.exec(ctx, q, rule.ID, rule.Name, rule.NodeID, rule.Metric,
		rule.Operator, rule.Threshold, rule.DurationSec, rule.Severity,
		string(channels), boolInt(rule.Enabled), now, now)
	return rule, err
}

func (s *Store) UpdateRule(ctx context.Context, id string, in RuleInput, now int64) (Rule, error) {
	if err := NormalizeRuleInput(&in); err != nil {
		return Rule{}, err
	}
	old, err := s.GetRule(ctx, id)
	if err != nil {
		return Rule{}, err
	}
	rule := Rule{
		ID: old.ID, Name: in.Name, NodeID: in.NodeID, Metric: in.Metric,
		Operator: in.Operator, Threshold: in.Threshold, DurationSec: in.DurationSec,
		Severity: in.Severity, ChannelIDs: in.ChannelIDs,
		Enabled: enabledOr(in.Enabled, old.Enabled), CreatedAt: old.CreatedAt, UpdatedAt: now,
	}
	channels, _ := json.Marshal(rule.ChannelIDs)
	const q = `UPDATE sp_alert_rules SET name=?, node_id=?, metric=?, operator=?,
		threshold=?, duration_sec=?, severity=?, channel_ids=?, enabled=?, updated_at=?
		WHERE id=?`
	err = s.exec(ctx, q, rule.Name, rule.NodeID, rule.Metric, rule.Operator,
		rule.Threshold, rule.DurationSec, rule.Severity, string(channels),
		boolInt(rule.Enabled), now, id)
	return rule, err
}

func (s *Store) DeleteRule(ctx context.Context, id string) error {
	return s.exec(ctx, `DELETE FROM sp_alert_rules WHERE id=?`, id)
}

func (s *Store) CountEnabledRules(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM sp_alert_rules WHERE enabled=1`).Scan(&n)
	return n, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRule(row rowScanner) (Rule, error) {
	var rule Rule
	var channels string
	var enabled int
	err := row.Scan(&rule.ID, &rule.Name, &rule.NodeID, &rule.Metric, &rule.Operator,
		&rule.Threshold, &rule.DurationSec, &rule.Severity, &channels, &enabled,
		&rule.CreatedAt, &rule.UpdatedAt)
	if err != nil {
		return Rule{}, err
	}
	rule.Enabled = enabled != 0
	if err := json.Unmarshal([]byte(channels), &rule.ChannelIDs); err != nil {
		return Rule{}, fmt.Errorf("metrics: rule %s channel ids: %w", rule.ID, err)
	}
	if rule.ChannelIDs == nil {
		rule.ChannelIDs = []string{}
	}
	return rule, nil
}

func enabledOr(v *bool, fallback bool) bool {
	if v == nil {
		return fallback
	}
	return *v
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
