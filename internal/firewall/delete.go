package firewall

import (
	"context"
	"fmt"
	"strings"

	"saopanel/pkg/protocol"
)

// deleteMarkedLocked deletes every numbered ufw row whose comment is exactly
// our marker. It deletes the highest number first, re-reads status immediately
// before each delete, and aborts if that number no longer carries the same
// marked rule. Unmarked rules never enter this path.
func (m *Manager) deleteMarkedLocked(ctx context.Context, rule protocol.FirewallRule) error {
	for attempt := 0; attempt < 16; attempt++ {
		rows, warnings, err := m.listNumberedLocked(ctx)
		if err != nil {
			return err
		}
		if len(warnings) > 0 {
			return coded(protocol.CodeFirewallRollbackFailed,
				"存在无法解析的 saopanel 规则，停止删除："+strings.Join(warnings, "；"))
		}
		target, ok := highestRuleByID(rows, rule.ID)
		if !ok {
			return nil
		}
		if err := m.verifyNumberLocked(ctx, target.Number, rule); err != nil {
			return err
		}
		res, err := m.runLocked(ctx, deleteRuleArgv(target.Number)...)
		if err != nil {
			return coded(protocol.CodeFirewallRollbackFailed, "执行 ufw 删除失败："+err.Error())
		}
		if res.ExitCode != 0 {
			return coded(protocol.CodeFirewallRollbackFailed,
				"ufw 删除规则失败："+commandDetail(res))
		}
	}
	return coded(protocol.CodeFirewallRollbackFailed, "同一标记规则数量异常，已停止删除")
}

func highestRuleByID(rows []protocol.FirewallManagedRule, id string) (protocol.FirewallManagedRule, bool) {
	var best protocol.FirewallManagedRule
	found := false
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		if !found || row.Number > best.Number {
			best, found = row, true
		}
	}
	return best, found
}

// verifyNumberLocked is the second read required before deletion: the numbered
// list may have shifted between parsing and the write.
func (m *Manager) verifyNumberLocked(ctx context.Context, number int, rule protocol.FirewallRule) error {
	rows, warnings, err := m.listNumberedLocked(ctx)
	if err != nil {
		return err
	}
	if len(warnings) > 0 {
		return coded(protocol.CodeFirewallRollbackFailed,
			"删除前复查发现无法解析的 saopanel 规则，已停止")
	}
	for _, row := range rows {
		if row.Number != number {
			continue
		}
		if !sameManagedRule(rule, row) {
			return coded(protocol.CodeFirewallRollbackFailed,
				fmt.Sprintf("ufw 第 %d 条已不再是同一条受管规则，已停止删除", number))
		}
		return nil
	}
	return coded(protocol.CodeFirewallRollbackFailed,
		fmt.Sprintf("ufw 第 %d 条在删除前消失，编号已变化，已停止", number))
}
