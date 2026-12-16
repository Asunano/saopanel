package firewallrules

// Panel metadata hooks. The host marker stays the source of truth for a rule;
// these helpers only record the note, created/updated time, group and last
// status after the host accepted the change. A metadata failure is reported as
// a warning on the result instead of pretending the host write did not happen.

import (
	"time"

	"saopanel/internal/firewallstate"
)

func (m *Manager) recordRuleMeta(marker, groupID, backend, note string,
	createdAt time.Time) []string {
	if m.opts.RecordRuleMeta == nil {
		return nil
	}
	meta := firewallstate.NewRuleMeta(marker, groupID, backend, note, m.now())
	if !createdAt.IsZero() {
		meta.CreatedAt = createdAt.UTC()
	}
	if err := m.opts.RecordRuleMeta(meta); err != nil {
		return []string{"规则已写入主机，但面板元数据保存失败：" + err.Error()}
	}
	return nil
}

func (m *Manager) forgetRuleMeta(marker string) []string {
	if m.opts.DeleteRuleMeta == nil {
		return nil
	}
	if err := m.opts.DeleteRuleMeta(marker); err != nil {
		return []string{"规则已从主机删除，但面板元数据清理失败：" + err.Error()}
	}
	return nil
}
