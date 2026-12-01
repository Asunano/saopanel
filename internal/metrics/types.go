// Package metrics persists host metric samples and evaluates threshold alerts.
//
// The node agent already pushes a bounded in-memory snapshot ring. This package
// adds the durable 7-day history the monitor page needs and the rule/event
// state that turns a threshold into an operator-visible alert.
package metrics

import (
	"time"

	"saopanel/pkg/protocol"
)

// Sample is one durable 60-second point. Network counters are bytes/second.
type Sample struct {
	NodeID      string  `json:"node_id"`
	TS          int64   `json:"ts"`
	CPU         float64 `json:"cpu"`
	MemUsedKB   uint64  `json:"mem_used_kb"`
	MemTotalKB  uint64  `json:"mem_total_kb"`
	DiskUsedKB  uint64  `json:"disk_used_kb"`
	DiskTotalKB uint64  `json:"disk_total_kb"`
	Load1       float64 `json:"load1"`
	Load5       float64 `json:"load5"`
	Load15      float64 `json:"load15"`
	NetRX       float64 `json:"net_rx"`
	NetTX       float64 `json:"net_tx"`
}

// Point is the history response row. Percentages are derived once on the
// server so every chart uses the same denominator.
type Point struct {
	TS          int64   `json:"ts"`
	CPU         float64 `json:"cpu"`
	MemUsedKB   uint64  `json:"mem_used_kb"`
	MemTotalKB  uint64  `json:"mem_total_kb"`
	MemPct      float64 `json:"mem_pct"`
	DiskUsedKB  uint64  `json:"disk_used_kb"`
	DiskTotalKB uint64  `json:"disk_total_kb"`
	DiskPct     float64 `json:"disk_pct"`
	Load1       float64 `json:"load1"`
	Load5       float64 `json:"load5"`
	Load15      float64 `json:"load15"`
	NetRX       float64 `json:"net_rx"`
	NetTX       float64 `json:"net_tx"`
}

// History is GET /api/monitor/history.
type History struct {
	Node    string  `json:"node"`
	Range   string  `json:"range"`
	StepSec int     `json:"step_sec"`
	From    int64   `json:"from"`
	To      int64   `json:"to"`
	Points  []Point `json:"points"`
	Count   int     `json:"count"`
}

// Rule is one threshold alert. NodeID empty means every online node.
type Rule struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	NodeID      string   `json:"node_id,omitempty"`
	Metric      string   `json:"metric"`
	Operator    string   `json:"operator"`
	Threshold   float64  `json:"threshold"`
	DurationSec int      `json:"duration_sec"`
	Severity    string   `json:"severity"`
	ChannelIDs  []string `json:"channel_ids"`
	Enabled     bool     `json:"enabled"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
}

// RuleInput is the create/update payload shared by HTTP and AI tools.
type RuleInput struct {
	Name        string   `json:"name"`
	NodeID      string   `json:"node_id,omitempty"`
	Metric      string   `json:"metric"`
	Operator    string   `json:"operator"`
	Threshold   float64  `json:"threshold"`
	DurationSec int      `json:"duration_sec"`
	Severity    string   `json:"severity"`
	ChannelIDs  []string `json:"channel_ids,omitempty"`
	Enabled     *bool    `json:"enabled,omitempty"`
}

// Event is one alert episode. A rule creates at most one open event per node.
type Event struct {
	ID        string  `json:"id"`
	RuleID    string  `json:"rule_id"`
	RuleName  string  `json:"rule_name"`
	NodeID    string  `json:"node_id"`
	Metric    string  `json:"metric"`
	Operator  string  `json:"operator"`
	Threshold float64 `json:"threshold"`
	Value     float64 `json:"value"`
	Severity  string  `json:"severity"`
	Status    string  `json:"status"`
	Message   string  `json:"message"`
	StartedAt int64   `json:"started_at"`
	UpdatedAt int64   `json:"updated_at"`
	AckedAt   int64   `json:"acked_at,omitempty"`
	ClosedAt  int64   `json:"closed_at,omitempty"`
}

// Channel is one notification target. Only webhook is implemented in v1.
type Channel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// ChannelInput is the create/update payload.
type ChannelInput struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// Overview is GET /api/monitor/overview.
type Overview struct {
	OpenEvents    int   `json:"open_events"`
	EnabledRules  int   `json:"enabled_rules"`
	LatestSample  int64 `json:"latest_sample,omitempty"`
	RetentionDays int   `json:"retention_days"`
}

// SampleFromSnapshot converts the agent's snapshot to a durable row.
func SampleFromSnapshot(nodeID string, snap protocol.Snapshot, at time.Time) Sample {
	return Sample{
		NodeID: nodeID, TS: at.Unix(),
		CPU:       snap.CPU.UsagePct,
		MemUsedKB: snap.Mem.UsedKB, MemTotalKB: snap.Mem.TotalKB,
		DiskUsedKB: snap.Disk.UsedKB, DiskTotalKB: snap.Disk.TotalKB,
		Load1: snap.Load.One, Load5: snap.Load.Five, Load15: snap.Load.Fifteen,
		NetRX: snap.Net.RXBps, NetTX: snap.Net.TXBps,
	}
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func pointFromSample(s Sample) Point {
	return Point{
		TS: s.TS, CPU: s.CPU,
		MemUsedKB: s.MemUsedKB, MemTotalKB: s.MemTotalKB, MemPct: pct(s.MemUsedKB, s.MemTotalKB),
		DiskUsedKB: s.DiskUsedKB, DiskTotalKB: s.DiskTotalKB, DiskPct: pct(s.DiskUsedKB, s.DiskTotalKB),
		Load1: s.Load1, Load5: s.Load5, Load15: s.Load15, NetRX: s.NetRX, NetTX: s.NetTX,
	}
}

// PointFromSnapshot is the in-memory fallback used before the first durable
// sample exists. It mirrors the SQL row projection exactly.
func PointFromSnapshot(snap protocol.Snapshot) Point {
	return Point{
		TS: snap.TakenAt, CPU: snap.CPU.UsagePct,
		MemUsedKB: snap.Mem.UsedKB, MemTotalKB: snap.Mem.TotalKB,
		MemPct:     pct(snap.Mem.UsedKB, snap.Mem.TotalKB),
		DiskUsedKB: snap.Disk.UsedKB, DiskTotalKB: snap.Disk.TotalKB,
		DiskPct: pct(snap.Disk.UsedKB, snap.Disk.TotalKB),
		Load1:   snap.Load.One, Load5: snap.Load.Five, Load15: snap.Load.Fifteen,
		NetRX: snap.Net.RXBps, NetTX: snap.Net.TXBps,
	}
}
