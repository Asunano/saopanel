package sshdharden

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// ExpiryLoop closes the old-port escape hatch when its 24 hours are over. It
// runs on the agent, not the panel, so the window still expires while the link
// is down. A restart simply reads the state file and continues waiting.
func (m *Manager) ExpiryLoop(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := m.Expire(ctx); err != nil {
			log.Warn("ssh escape port expiry", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Expire removes the old Port lines once the deadline has passed. It is a
// no-op before the deadline and when no escape state exists.
func (m *Manager) Expire(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return coded(protocol.CodeSSHUnavailable, "SSH 执行层未初始化")
	}
	state, err := readState(m.opts.StateDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return coded(protocol.CodeSSHConfigInvalid, "读取旧端口状态失败："+err.Error())
	}
	if m.now().Before(state.Until) {
		return nil
	}
	t, err := m.resolveTarget()
	if err != nil {
		return err
	}
	if state.ManagedPath != t.managed || state.MainPath != t.main || state.Unit != t.unit {
		return coded(protocol.CodeSSHConfigInvalid, "旧端口状态与当前 SSH 配置不一致")
	}
	old, err := os.ReadFile(state.ManagedPath)
	if err != nil {
		return coded(protocol.CodeSSHConfigInvalid, "读取托管配置失败："+err.Error())
	}
	next := removePorts(old, state.EscapePorts)
	if string(next) == string(old) {
		return m.finishExpiry()
	}
	snaps, _, err := m.opts.Host.Snapshot(state.ManagedPath)
	if err != nil {
		return coded(protocol.CodeSSHWriteFailed, "备份托管配置失败："+err.Error())
	}
	if err := m.opts.Host.WriteFile(state.ManagedPath, next, 0o644); err != nil {
		return coded(protocol.CodeSSHWriteFailed, "写入托管配置失败："+err.Error())
	}
	if _, err := m.runSshdTest(ctx, t); err != nil {
		return m.restoreExpiry(ctx, t, snaps, err)
	}
	if err := m.verifyExpire(ctx, t, state.NewPort); err != nil {
		return m.restoreExpiry(ctx, t, snaps, err)
	}
	if err := m.reload(ctx, t); err != nil {
		return m.restoreExpiry(ctx, t, snaps, err)
	}
	return m.finishExpiry()
}

func (m *Manager) finishExpiry() error {
	if err := m.opts.Host.Remove(statePath(m.opts.StateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return coded(protocol.CodeSSHWriteFailed, "移除旧端口状态失败："+err.Error())
	}
	return nil
}

func (m *Manager) restoreExpiry(ctx context.Context, t target, snaps []Snapshot, cause error) error {
	if err := m.opts.Host.Restore(snaps); err != nil {
		return coded(protocol.CodeSSHRollbackFailed, "旧端口移除失败且恢复失败："+err.Error())
	}
	if _, err := m.runSshdTest(ctx, t); err != nil {
		return coded(protocol.CodeSSHRollbackFailed, "已恢复但 sshd -t 失败："+err.Error())
	}
	_ = m.reload(ctx, t)
	return cause
}

func (m *Manager) verifyExpire(ctx context.Context, t target, newPort int) error {
	out, err := m.opts.Host.SshdEffective(ctx, t.sshd, t.main)
	if err != nil {
		return coded(protocol.CodeSSHValidateFailed, "sshd -T 失败："+strings.TrimSpace(out))
	}
	got := parseEffective(out)
	if len(got.ports) != 1 || got.ports[0] != newPort {
		return coded(protocol.CodeSSHValidateFailed, "旧端口移除后生效端口不是单一新端口")
	}
	return nil
}

func removePorts(text []byte, ports []int) []byte {
	lines := strings.Split(string(text), "\n")
	kept := lines[:0]
	for _, line := range lines {
		if activeDirective(line, "port") {
			fields := strings.Fields(strings.TrimSpace(line))
			if len(fields) >= 2 {
				if n, err := strconv.Atoi(fields[1]); err == nil && hasPort(ports, n) {
					continue
				}
			}
		}
		kept = append(kept, line)
	}
	return []byte(strings.Join(kept, "\n"))
}
