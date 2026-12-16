package firewallrules

// Takeover rollback. It removes only the markers this run created, restores the
// service states it changed and writes back the daemon files it captured.
// Nothing here flushes a table, changes a default policy or deletes a chain, and
// nothing touches a rule the run did not create.

import (
	"context"
	"strconv"
	"strings"
)

// nftFragmentRemover is the optional primitive for restoring "no fragment".
// The agent host implements it; a test or older adapter that does not simply
// reports the limitation instead of pretending the file was removed.
type nftFragmentRemover interface {
	RemoveNFTPersistence() error
}

// persistenceRemover removes one fixed distro rules file.
type persistenceRemover interface {
	RemovePersistence(name string) error
}

func (m *Manager) rollbackTakeover(ctx context.Context, run *takeoverRun) TakeoverRollback {
	rb := TakeoverRollback{Attempted: rollbackNeeded(run), Steps: []TakeoverStep{}}
	if !rb.Attempted {
		return rb
	}
	m.rollbackCreated(ctx, run, &rb)
	if run.targetEnabled {
		m.rollbackDisableTarget(ctx, run, &rb)
	}
	for _, source := range run.disabledSources {
		m.rollbackRestoreSource(ctx, source, &rb)
	}
	m.rollbackFiles(ctx, run, &rb)
	rb.OK = rollbackStepsOK(rb.Steps)
	rb.Detail = rollbackDetail(rb.Steps)
	if !rb.OK {
		rb.Partial = true
	}
	return rb
}

func rollbackNeeded(run *takeoverRun) bool {
	return len(run.created) > 0 || run.targetEnabled ||
		len(run.disabledSources) > 0 || len(run.persistNames) > 0
}

func rollbackStepsOK(steps []TakeoverStep) bool {
	for _, step := range steps {
		if !step.OK {
			return false
		}
	}
	return true
}

func rollbackDetail(steps []TakeoverStep) string {
	var failed []string
	for _, step := range steps {
		if !step.OK && step.Detail != "" {
			failed = append(failed, step.Detail)
		}
	}
	return strings.Join(failed, "；")
}

func (rb *TakeoverRollback) add(step TakeoverStep) { rb.Steps = append(rb.Steps, step) }

// rollbackCreated removes the target markers in reverse order. An inactive UFW
// cannot delete by number, which is the one pre-enable window the apply
// documents as a partial rollback.
func (m *Manager) rollbackCreated(ctx context.Context, run *takeoverRun, rb *TakeoverRollback) {
	if len(run.created) == 0 {
		return
	}
	if run.plan.target == "ufw" {
		if active, err := m.ufwActive(ctx); err != nil || !active {
			rb.add(TakeoverStep{Step: "remove_created", Backend: "ufw", OK: false,
				Detail: "UFW 未启用，无法按编号删除刚写入的预配置规则；规则仍保留在 UFW 配置中，启用后会生效"})
			return
		}
	}
	ok, failed := true, 0
	for i := len(run.created) - 1; i >= 0; i-- {
		group := run.created[i]
		m.rollbackRule(ctx, group.expansion, group.marker)
		exists, err := m.takeoverMarkerExists(ctx, group.expansion, group.marker)
		if err != nil || exists {
			ok = false
			failed++
			continue
		}
		m.forgetRuleMeta(group.marker)
	}
	detail := "已删除本次创建的目标规则"
	if !ok {
		detail = strconv.Itoa(failed) + " 个标记规则未能确认删除"
	}
	rb.add(TakeoverStep{Step: "remove_created", Backend: run.plan.target, OK: ok, Detail: detail})
}

func (m *Manager) rollbackDisableTarget(ctx context.Context, run *takeoverRun, rb *TakeoverRollback) {
	var err error
	switch run.plan.target {
	case "ufw":
		err = m.runUnit(ctx, "ufw", "disable")
	case "firewalld", "nftables":
		err = m.runUnit(ctx, "systemctl", "disable", "--now", run.plan.target)
	}
	rb.add(TakeoverStep{Step: "disable_target", Backend: run.plan.target,
		OK: err == nil, Detail: errorOr(err, "已恢复目标后端为接管前的停用状态")})
}

func (m *Manager) rollbackRestoreSource(ctx context.Context, source string, rb *TakeoverRollback) {
	var err error
	switch source {
	case "ufw":
		err = m.runUnit(ctx, "ufw", "--force", "enable")
	case "firewalld", "nftables":
		err = m.runUnit(ctx, "systemctl", "enable", "--now", source)
	}
	rb.add(TakeoverStep{Step: "restore_source", Backend: source,
		OK: err == nil, Detail: errorOr(err, "已恢复到接管前的启用状态")})
}

// rollbackFiles writes back the daemon files captured before the run. A file
// that did not exist is removed only when the host exposes the narrow remover;
// otherwise the limitation is reported, not hidden.
func (m *Manager) rollbackFiles(ctx context.Context, run *takeoverRun, rb *TakeoverRollback) {
	if run.plan.target == "nftables" || takeoverContains(run.plan.sources, "nftables") {
		m.rollbackNftFragment(run, rb)
	}
	for _, name := range run.persistNames {
		if name != "rules.v4" && name != "rules.v6" {
			continue
		}
		state := run.plan.assets.Persistence[name]
		m.rollbackPersistenceFile(name, state, rb)
	}
}

func (m *Manager) rollbackNftFragment(run *takeoverRun, rb *TakeoverRollback) {
	state := run.plan.assets.NftFragment
	if state.Exists {
		_, err := m.opts.Host.WriteNFTPersistence(state.Data)
		rb.add(TakeoverStep{Step: "restore_file", Backend: "nftables",
			OK: err == nil, Detail: errorOr(err, "已恢复 "+NFTPersistencePath)})
		return
	}
	remover, ok := m.opts.Host.(nftFragmentRemover)
	if !ok {
		rb.add(TakeoverStep{Step: "restore_file", Backend: "nftables", OK: false,
			Detail: NFTPersistencePath + " 接管前不存在，但执行层不支持删除；文件保留"})
		return
	}
	err := remover.RemoveNFTPersistence()
	rb.add(TakeoverStep{Step: "restore_file", Backend: "nftables",
		OK: err == nil, Detail: errorOr(err, "已删除本次创建的 "+NFTPersistencePath)})
}

func (m *Manager) rollbackPersistenceFile(name string, state takeoverFileState,
	rb *TakeoverRollback) {
	if state.Exists {
		_, err := m.opts.Host.WritePersistence(name, state.Data)
		rb.add(TakeoverStep{Step: "restore_file", Backend: name,
			OK: err == nil, Detail: errorOr(err, "已恢复 "+state.Path)})
		return
	}
	remover, ok := m.opts.Host.(persistenceRemover)
	if !ok {
		rb.add(TakeoverStep{Step: "restore_file", Backend: name, OK: false,
			Detail: name + " 接管前不存在，但执行层不支持删除；文件保留"})
		return
	}
	err := remover.RemovePersistence(name)
	rb.add(TakeoverStep{Step: "restore_file", Backend: name,
		OK: err == nil, Detail: errorOr(err, "已删除本次创建的持久化文件")})
}

func errorOr(err error, success string) string {
	if err != nil {
		return err.Error()
	}
	return success
}
