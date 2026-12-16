package firewallrules

import (
	"strings"

	"saopanel/internal/firewallstate"
)

// mode returns the persisted management backend. The zero value is auto: an
// auto request has no write target until the caller names one.
func (m *Manager) mode() string {
	if m.opts.Mode == nil {
		return firewallstate.ModeAuto
	}
	return firewallstate.NormalizeMode(m.opts.Mode())
}

// effectiveBackend resolves an empty or "auto" request backend against the
// persisted selection. Explicit backends are validated by normalizeAddRule and
// friends; a request that leaves the choice to auto must have a concrete mode.
func (m *Manager) effectiveBackend(requested string) (string, error) {
	backend := strings.ToLower(strings.TrimSpace(requested))
	if backend != "" && backend != firewallstate.ModeAuto {
		return backend, nil
	}
	mode := m.mode()
	if mode == firewallstate.ModeAuto {
		return "", coded(CodeArgsInvalid,
			"未选择管理后端；请在请求中指定 backend，或先切换管理后端")
	}
	return mode, nil
}

// recordPersist stores the last attempt, if a store is wired. A store failure
// must not turn a live rule into a failed one: the PersistResult already tells
// the operator whether the save itself worked.
func (m *Manager) recordPersist(backend string, out PersistResult) {
	if m.opts.RecordPersist == nil || !out.Attempted {
		return
	}
	_ = m.opts.RecordPersist(firewallstate.SaveRecord{
		Backend: backend, Attempted: out.Attempted, Saved: out.Saved,
		Tool: out.Tool, Path: out.Path, Detail: out.Detail, At: m.now(),
	})
}

func (m *Manager) snapshot(kind, text string) (string, []string) {
	if m.opts.SaveSnapshot == nil || text == "" {
		return "", nil
	}
	path, err := m.opts.SaveSnapshot(kind, []byte(text))
	if err != nil {
		return "", []string{"快照写入失败：" + err.Error()}
	}
	return path, nil
}

func (m *Manager) lastSave() *firewallstate.SaveRecord {
	if m.opts.LastSave == nil {
		return nil
	}
	record := m.opts.LastSave()
	if record == nil {
		return nil
	}
	record.At = record.At.UTC()
	return record
}
