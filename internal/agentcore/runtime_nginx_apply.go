package agentcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const nginxApplyTimeout = 15 * time.Second

func (m *nginxManager) Adopt(ctx context.Context, req protocol.NginxAdoptRequest) (protocol.NginxAdoptResult, error) {
	if req.DryRun {
		state, err := m.plan(ctx, true)
		if err != nil {
			return protocol.NginxAdoptResult{}, err
		}
		return state.Result, nil
	}
	if !strings.EqualFold(strings.TrimSpace(req.Confirm), strings.TrimSpace(m.hostname)) {
		return protocol.NginxAdoptResult{}, &codedError{
			code: protocol.CodeTakeoverConfirmInvalid,
			msg:  "confirm 必须与主机名完全一致",
		}
	}
	if m.applyMu != nil && !m.applyMu.TryLock() {
		return protocol.NginxAdoptResult{}, &codedError{
			code: protocol.CodeNginxBusy, msg: "已有 nginx 接管正在执行",
		}
	}
	if m.applyMu != nil {
		defer m.applyMu.Unlock()
	}
	record, err := m.plans.take(req.PlanToken, m.now())
	if err != nil {
		return protocol.NginxAdoptResult{}, err
	}
	state, err := m.plan(ctx, false)
	if err != nil {
		return protocol.NginxAdoptResult{}, err
	}
	if record.hostname != m.hostname || record.fingerprint != state.Fingerprint {
		return protocol.NginxAdoptResult{}, &codedError{
			code: protocol.CodeTakeoverPlanInvalid,
			msg:  "主机 nginx 状态已变化，请重新预演",
		}
	}
	state.Result.PlanToken = ""
	if !state.Result.Changed {
		return state.Result, nil
	}
	return m.apply(ctx, state)
}

type nginxApplyTxn struct {
	bodyWritten    bool
	symlinkCreated bool
	confWritten    bool
	tested         bool
	reloaded       bool
	backupDir      string
}

func (m *nginxManager) apply(ctx context.Context, state *nginxPlanState) (protocol.NginxAdoptResult, error) {
	txn := nginxApplyTxn{backupDir: state.Result.BackupTarget}
	if state.HostChanged {
		dir, err := m.writeBackup(state)
		if err != nil {
			state.Result.State = "failed"
			return state.Result, err
		}
		txn.backupDir = dir
		state.Result.BackupTarget = dir
	}
	if state.BodyChanged {
		if err := m.writeBody(state.BodyExpected); err != nil {
			return m.failApply(ctx, state, txn, protocol.CodeNginxTestFailed,
				"写入面板 nginx include 失败："+err.Error())
		}
		txn.bodyWritten = true
	}
	if state.SymlinkNeeded {
		if err := m.createSymlink(state.PointerPath); err != nil {
			return m.failApply(ctx, state, txn, protocol.CodeNginxIncludeConflict,
				"创建 nginx conf.d 符号链接失败："+err.Error())
		}
		txn.symlinkCreated = true
	}
	if state.HostChanged {
		mode := state.ConfMode
		if mode == 0 {
			mode = 0o644
		}
		if err := writeAtomic(state.Result.ConfPath, state.ConfNew, mode); err != nil {
			return m.failApply(ctx, state, txn, protocol.CodeTakeoverUnavailable,
				"写入宿主 nginx.conf 失败："+err.Error())
		}
		txn.confWritten = true
	}
	output, err := m.runNginx(ctx, state.Result.NginxBin, "-t")
	txn.tested = true
	state.Result.TestOutput = output
	if err != nil {
		return m.failApply(ctx, state, txn, protocol.CodeNginxTestFailed,
			"nginx -t 失败："+output)
	}
	output, err = m.runNginx(ctx, state.Result.NginxBin, "-s", "reload")
	txn.reloaded = true
	state.Result.ReloadOutput = output
	if err != nil {
		return m.failApply(ctx, state, txn, protocol.CodeNginxReloadFailed,
			"nginx -s reload 失败："+output)
	}
	state.Result.State = "adopted"
	state.Result.Changed = true
	state.Result.Applied = true
	state.Result.Reloaded = true
	state.Result.BodyOK = true
	state.Result.SymlinkOK = true
	state.Result.HostInclude = true
	return state.Result, nil
}

func (m *nginxManager) failApply(ctx context.Context, state *nginxPlanState, txn nginxApplyTxn,
	code, msg string) (protocol.NginxAdoptResult, error) {
	rolled, rollbackErr := m.rollback(ctx, state, txn)
	state.Result.RolledBack = rolled
	state.Result.State = "failed"
	if rollbackErr != nil {
		return state.Result, &codedError{
			code: protocol.CodeNginxRollbackFailed,
			msg:  msg + "; 回滚失败：" + rollbackErr.Error(),
		}
	}
	if rolled {
		msg += "; 已恢复接管前配置并重新 reload"
	}
	return state.Result, &codedError{code: code, msg: msg}
}

func (m *nginxManager) rollback(ctx context.Context, state *nginxPlanState, txn nginxApplyTxn) (bool, error) {
	changed := txn.bodyWritten || txn.symlinkCreated || txn.confWritten
	if !changed {
		return false, nil
	}
	if txn.confWritten {
		backup := filepath.Join(txn.backupDir, "nginx.conf")
		raw, err := os.ReadFile(backup)
		if err != nil {
			return false, fmt.Errorf("read nginx.conf backup: %w", err)
		}
		mode := state.ConfMode
		if mode == 0 {
			mode = 0o644
		}
		if err := writeAtomic(state.Result.ConfPath, raw, mode); err != nil {
			return false, err
		}
	}
	if txn.symlinkCreated {
		if err := os.Remove(state.PointerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	if txn.bodyWritten {
		if state.BodyExisted {
			if err := writeAtomic(m.includePath, state.BodyRaw, 0o644); err != nil {
				return false, err
			}
		} else if err := os.Remove(m.includePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	if txn.tested || txn.reloaded {
		if _, err := m.runNginx(ctx, state.Result.NginxBin, "-t"); err != nil {
			return false, fmt.Errorf("restored nginx -t failed: %w", err)
		}
		if _, err := m.runNginx(ctx, state.Result.NginxBin, "-s", "reload"); err != nil {
			return false, fmt.Errorf("restored nginx reload failed: %w", err)
		}
	}
	return true, nil
}

func (m *nginxManager) writeBody(body []byte) error {
	if err := os.MkdirAll(filepath.Dir(m.includePath), 0o755); err != nil {
		return err
	}
	return writeAtomic(m.includePath, body, 0o644)
}

func (m *nginxManager) createSymlink(pointer string) error {
	if err := os.MkdirAll(filepath.Dir(pointer), 0o755); err != nil {
		return err
	}
	return os.Symlink(m.includePath, pointer)
}

func (m *nginxManager) runNginx(ctx context.Context, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nginxApplyTimeout)
	defer cancel()
	stdout, stderr, err := m.runner.Run(ctx, bin, args...)
	out := trimRuntimeOutput(runtimeOutput(stdout, stderr))
	return out, err
}

func (m *nginxManager) writeBackup(state *nginxPlanState) (string, error) {
	dir := state.Result.BackupTarget
	if dir == "" {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "缺少 nginx 备份目标"}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法创建 nginx 备份目录"}
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法创建本次 nginx 备份目录"}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法设置 nginx 备份目录权限"}
	}
	if err := writeAtomic(filepath.Join(dir, "nginx.conf"), state.ConfRaw, 0o600); err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法写入 nginx.conf 备份"}
	}
	manifest := map[string]any{
		"created_at":    m.now().UTC().Format(time.RFC3339Nano),
		"conf_path":     state.Result.ConfPath,
		"nginx_version": state.Result.NginxVersion,
		"sha_before":    shaHex(state.ConfRaw),
		"sha_after":     shaHex(state.ConfNew),
		"diff":          lineDiff(state.Result.ConfPath, state.ConfRaw, state.ConfNew),
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法生成 nginx 备份 manifest"}
	}
	raw = append(raw, '\n')
	if err := writeAtomic(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		return "", &codedError{code: protocol.CodeNginxTestFailed, msg: "无法写入 nginx 备份 manifest"}
	}
	return dir, nil
}

func shaHex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
