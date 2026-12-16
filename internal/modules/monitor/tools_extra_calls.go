package monitor

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"saopanel/internal/metrics"
)

type ruleUpdateArgs struct {
	ID string `json:"id"`
	metrics.RuleInput
}

type channelIDArgs struct {
	ID string `json:"id"`
}

type channelUpdateArgs struct {
	ID string `json:"id"`
	metrics.ChannelInput
}

type channelDeleteArgs struct {
	ID      string `json:"id"`
	Confirm string `json:"confirm"`
}

func normalizeChannelID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" || len(id) > 64 {
		return "", metrics.CodeError(codeBadRequest, "id 长度必须在 1..64")
	}
	return id, nil
}

func validateRuleUpdateArgs(in *ruleUpdateArgs) error {
	id, err := normalizeChannelID(in.ID)
	if err != nil {
		return err
	}
	in.ID = id
	return metrics.NormalizeRuleInput(&in.RuleInput)
}

func validateChannelUpdateArgs(in *channelUpdateArgs) error {
	id, err := normalizeChannelID(in.ID)
	if err != nil {
		return err
	}
	in.ID = id
	in.URL = strings.TrimSpace(in.URL)
	if in.URL != "" {
		return metrics.NormalizeChannelInput(&in.ChannelInput)
	}
	// An omitted/blank URL means "keep the stored URL". Validate the rest of
	// the fields now; toolChannelUpdate resolves the stored URL and validates
	// the resulting input before writing.
	const placeholderURL = "https://placeholder.invalid/"
	in.URL = placeholderURL
	err = metrics.NormalizeChannelInput(&in.ChannelInput)
	in.URL = ""
	return err
}

func validateChannelDeleteArgs(in *channelDeleteArgs) error {
	id, err := normalizeChannelID(in.ID)
	if err != nil {
		return err
	}
	in.ID = id
	in.Confirm = strings.TrimSpace(in.Confirm)
	if in.Confirm == "" || len(in.Confirm) > 80 {
		return metrics.CodeError(codeBadRequest, "confirm 长度必须在 1..80")
	}
	return nil
}

func (m *Module) toolOverview(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in struct{}
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	return m.buildOverview(ctx)
}

func (m *Module) toolRuleUpdate(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in ruleUpdateArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	if err := validateRuleUpdateArgs(&in); err != nil {
		return nil, err
	}
	rule, err := m.store.UpdateRule(ctx, in.ID, in.RuleInput, m.deps.Now().Unix())
	if err != nil {
		return nil, err
	}
	m.auditRuleCtx(ctx, "monitor.rule.update", rule, nil)
	return rule, nil
}

func (m *Module) toolChannels(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in struct{}
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	list, err := m.store.ListChannels(ctx)
	if err != nil {
		return nil, err
	}
	views := channelViews(list)
	return map[string]any{"channels": views, "count": len(views)}, nil
}

func (m *Module) toolChannelCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in metrics.ChannelInput
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	if err := metrics.NormalizeChannelInput(&in); err != nil {
		return nil, err
	}
	ch, err := m.store.CreateChannel(ctx, in, m.deps.Now().Unix())
	if err != nil {
		return nil, err
	}
	m.auditChannelCtx(ctx, "monitor.channel.create", ch)
	return channelView(ch), nil
}

func (m *Module) toolChannelUpdate(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in channelUpdateArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	if err := validateChannelUpdateArgs(&in); err != nil {
		return nil, err
	}
	existing, err := m.store.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	preserveChannelURL(&in.ChannelInput, existing)
	if err := metrics.NormalizeChannelInput(&in.ChannelInput); err != nil {
		return nil, err
	}
	ch, err := m.store.UpdateChannel(ctx, existing.ID, in.ChannelInput, m.deps.Now().Unix())
	if err != nil {
		return nil, err
	}
	m.auditChannelCtx(ctx, "monitor.channel.update", ch)
	return channelView(ch), nil
}

func (m *Module) toolChannelDelete(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in channelDeleteArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	if err := validateChannelDeleteArgs(&in); err != nil {
		return nil, err
	}
	ch, err := m.store.GetChannel(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	if in.Confirm != ch.Name {
		return nil, metrics.CodeError("monitor_confirm_invalid", "confirm 必须等于渠道名称")
	}
	if err := m.store.DeleteChannel(ctx, ch.ID); err != nil {
		return nil, err
	}
	m.auditChannelCtx(ctx, "monitor.channel.delete", ch)
	return map[string]any{"deleted": true, "id": ch.ID}, nil
}

func (m *Module) toolChannelTest(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := m.toolGate(ctx); err != nil {
		return nil, err
	}
	if err := m.ready(); err != nil {
		return nil, err
	}
	var in channelIDArgs
	if err := decodeTool(raw, &in); err != nil {
		return nil, err
	}
	id, err := normalizeChannelID(in.ID)
	if err != nil {
		return nil, err
	}
	ch, err := m.store.GetChannel(ctx, id)
	if err != nil {
		return nil, err
	}
	testCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := m.channelTester().Test(testCtx, ch); err != nil {
		return nil, metrics.CodeError("monitor_webhook_failed", sanitizeChannelError(err, ch.URL))
	}
	m.auditChannelTest(ctx, ch)
	return map[string]any{"ok": true, "channel": ch.ID}, nil
}
