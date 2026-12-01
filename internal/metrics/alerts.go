package metrics

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/rt"
	"saopanel/pkg/protocol"
)

// Evaluator turns threshold rules into durable events. The "since" map is the
// duration gate: a condition must remain true for DurationSec before an event
// and notification are created.
type Evaluator struct {
	Store    *Store
	List     func() []nodehub.NodeView
	Notifier *Notifier
	Logger   *slog.Logger
	Interval time.Duration
	Now      func() time.Time

	mu     sync.Mutex
	since  map[string]time.Time
	closed map[string]bool
}

func (e *Evaluator) Run(ctx context.Context) {
	if e == nil || e.Store == nil {
		return
	}
	if e.Logger == nil {
		e.Logger = slog.Default()
	}
	if e.Interval <= 0 {
		e.Interval = time.Minute
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.Notifier == nil {
		e.Notifier = NewNotifier(nil)
	}
	e.mu.Lock()
	if e.since == nil {
		e.since = make(map[string]time.Time)
	}
	if e.closed == nil {
		e.closed = make(map[string]bool)
	}
	e.mu.Unlock()

	e.EvaluateOnce(ctx)
	tick := time.NewTicker(e.Interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			e.EvaluateOnce(ctx)
		}
	}
}

// EvaluateOnce runs one pass. It is exported for tests and for a manual
// "evaluate now" action if one is added later.
func (e *Evaluator) EvaluateOnce(ctx context.Context) {
	if e == nil || e.Store == nil || e.List == nil {
		return
	}
	if e.Logger == nil {
		e.Logger = slog.Default()
	}
	if e.Now == nil {
		e.Now = time.Now
	}
	if e.Notifier == nil {
		e.Notifier = NewNotifier(nil)
	}
	e.mu.Lock()
	if e.since == nil {
		e.since = make(map[string]time.Time)
	}
	if e.closed == nil {
		e.closed = make(map[string]bool)
	}
	e.mu.Unlock()
	rules, err := e.Store.ListEnabledRules(ctx)
	if err != nil {
		e.Logger.Warn("alert rules", "err", err)
		return
	}
	nodes := e.List()
	channels := e.channelMap(ctx)
	for _, rule := range rules {
		for _, node := range nodes {
			if node.Status != "online" || node.Snapshot == nil {
				continue
			}
			if rule.NodeID != "" && rule.NodeID != node.ID {
				continue
			}
			e.evaluateNode(ctx, rule, node, channels)
		}
	}
}

func (e *Evaluator) evaluateNode(ctx context.Context, rule Rule, node nodehub.NodeView, channels map[string]Channel) {
	value, ok := metricValue(rule.Metric, *node.Snapshot)
	if !ok {
		return
	}
	key := rule.ID + "\x00" + node.ID
	now := e.Now().UTC()
	if !compare(value, rule.Operator, rule.Threshold) {
		e.mu.Lock()
		delete(e.since, key)
		delete(e.closed, key)
		e.mu.Unlock()
		if n, err := e.Store.ResolveOpenEvent(ctx, rule.ID, node.ID, now.Unix()); err != nil {
			e.Logger.Warn("alert resolve", "rule", rule.ID, "node", node.ID, "err", err)
		} else if n > 0 {
			e.Logger.Info("alert resolved", "rule", rule.ID, "node", node.ID)
		}
		return
	}

	e.mu.Lock()
	if e.closed[key] {
		e.mu.Unlock()
		return
	}
	start, seen := e.since[key]
	if !seen {
		start = now
		e.since[key] = now
	}
	e.mu.Unlock()
	if now.Sub(start) < time.Duration(rule.DurationSec)*time.Second {
		return
	}
	ev, open, err := e.Store.OpenEvent(ctx, rule.ID, node.ID)
	if err != nil {
		e.Logger.Warn("alert open lookup", "rule", rule.ID, "node", node.ID, "err", err)
		return
	}
	if open {
		_ = e.Store.TouchEvent(ctx, ev.ID, value, now.Unix())
		return
	}
	ev = Event{
		RuleID: rule.ID, RuleName: rule.Name, NodeID: node.ID, Metric: rule.Metric,
		Operator: rule.Operator, Threshold: rule.Threshold, Value: value,
		Severity: rule.Severity, Status: "firing", Message: eventMessage(rule, node.Name, value),
		StartedAt: now.Unix(), UpdatedAt: now.Unix(),
	}
	created, err := e.Store.CreateEvent(ctx, ev)
	if err != nil {
		e.Logger.Warn("alert create", "rule", rule.ID, "node", node.ID, "err", err)
		return
	}
	e.Logger.Info("alert firing", "rule", rule.ID, "node", node.ID, "value", value)
	e.notify(rule, created, channels)
}

// MarkClosed suppresses a manually closed episode until the condition first
// becomes false again. Without it the evaluator would reopen the same alert on
// its next minute tick while the threshold is still high.
func (e *Evaluator) MarkClosed(ruleID, nodeID string) {
	if e == nil {
		return
	}
	key := ruleID + "\x00" + nodeID
	e.mu.Lock()
	if e.closed == nil {
		e.closed = make(map[string]bool)
	}
	e.closed[key] = true
	e.mu.Unlock()
}

func (e *Evaluator) channelMap(ctx context.Context) map[string]Channel {
	out := make(map[string]Channel)
	list, err := e.Store.ListChannels(ctx)
	if err != nil {
		return out
	}
	for _, ch := range list {
		if ch.Enabled {
			out[ch.ID] = ch
		}
	}
	return out
}

func (e *Evaluator) notify(rule Rule, ev Event, channels map[string]Channel) {
	for _, id := range rule.ChannelIDs {
		ch, ok := channels[id]
		if !ok {
			continue
		}
		target := ch
		event := ev
		rt.GoTimeout("monitor.notify", 20*time.Second, func(notifyCtx context.Context) {
			if err := e.Notifier.Send(notifyCtx, target, event); err != nil {
				e.Logger.Warn("alert webhook", "channel", target.ID, "err", err)
			}
		})
	}
}

func metricValue(metric string, snap protocol.Snapshot) (float64, bool) {
	switch metric {
	case "cpu":
		if snap.CPU.WarmingUp {
			return 0, false
		}
		return snap.CPU.UsagePct, true
	case "mem":
		return snap.Mem.UsedPct, snap.Mem.TotalKB > 0
	case "disk":
		return snap.Disk.UsedPct, snap.Disk.TotalKB > 0
	case "load1":
		return snap.Load.One, true
	case "load5":
		return snap.Load.Five, true
	case "load15":
		return snap.Load.Fifteen, true
	default:
		return 0, false
	}
}

func compare(value float64, op string, threshold float64) bool {
	switch op {
	case "gt":
		return value > threshold
	case "gte":
		return value >= threshold
	case "lt":
		return value < threshold
	case "lte":
		return value <= threshold
	default:
		return false
	}
}
