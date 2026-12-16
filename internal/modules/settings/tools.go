package settings

// AI tools for panel operations: remote backup status/objects/test and update
// status/check. Editing panel.yaml, update.apply and restore stay human-only.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"time"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/pkg/tool"
)

type panelToolError struct {
	code string
	msg  string
}

func (e *panelToolError) Error() string { return e.msg }
func (e *panelToolError) Code() string  { return e.code }

func panelError(code, msg string) error { return &panelToolError{code: code, msg: msg} }

type panelObjectsArgs struct {
	Prefix string `json:"prefix,omitempty"`
	Limit  *int   `json:"limit,omitempty"`
}

// panelTools is the panel.* provider surface. RiskWrite on backup_remote.test
// lets the invoke approval gate require an approval per call.
func (m *Module) panelTools() []tool.Tool {
	return []tool.Tool{
		m.panelBackupStatusTool(),
		m.panelBackupObjectsTool(),
		m.panelBackupTestTool(),
		m.panelUpdateStatusTool(),
		m.panelUpdateCheckTool(),
	}
}

func decodePanelToolArgs(raw json.RawMessage, dst any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("extra JSON value")
		}
		return err
	}
	return nil
}

func validateEmptyPanelArgs(raw json.RawMessage) error {
	var in struct{}
	return decodePanelToolArgs(raw, &in)
}

func emptyPanelSchema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}

func (m *Module) panelBackupStatusTool() tool.Tool {
	return tool.Tool{
		Name: "panel.backup_remote.status", Title: "远端备份配置",
		Desc: "读取远端备份配置；凭据只返回已配置标记，不返回明文",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema:   emptyPanelSchema(),
		Validate: validateEmptyPanelArgs,
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			if err := validateEmptyPanelArgs(raw); err != nil {
				return nil, panelError("invalid_args", err.Error())
			}
			return m.panelBackupStatus()
		},
	}
}

func (m *Module) panelBackupStatus() (any, error) {
	if m.deps.ConfigPath == "" {
		return nil, panelError("settings_unavailable", "panel config path is not wired")
	}
	remote, dataDir, err := config.ReadRemoteBackup(m.deps.ConfigPath)
	if err != nil {
		m.deps.Logger.Error("read remote backup settings", "err", err)
		return nil, panelError("settings_unavailable", "cannot read remote backup settings")
	}
	return remote.View(dataDir), nil
}

func (m *Module) panelBackupObjectsTool() tool.Tool {
	return tool.Tool{
		Name: "panel.backup_remote.objects", Title: "远端备份对象列表",
		Desc: "列出远端备份对象；prefix 限 site/、database/、test/，limit 1..200 默认 100",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"prefix":{"type":"string","maxLength":256},` +
			`"limit":{"type":"integer","minimum":1,"maximum":200}}}`),
		Validate: func(raw json.RawMessage) error {
			var in panelObjectsArgs
			return decodePanelToolArgs(raw, &in)
		},
		Call: m.toolBackupObjects,
	}
}

func (m *Module) toolBackupObjects(ctx context.Context, raw json.RawMessage) (any, error) {
	var in panelObjectsArgs
	if err := decodePanelToolArgs(raw, &in); err != nil {
		return nil, panelError("invalid_args", err.Error())
	}
	prefix, err := normalizeObjectPrefix(in.Prefix)
	if err != nil {
		return nil, panelError("invalid_prefix", err.Error())
	}
	rawLimit := ""
	if in.Limit != nil {
		rawLimit = strconv.Itoa(*in.Limit)
	}
	limit, err := parseObjectLimit(rawLimit)
	if err != nil {
		return nil, panelError("invalid_limit", err.Error())
	}
	remote, err := m.remoteForTool()
	if err != nil {
		return nil, err
	}
	objects, err := remote.Provider.List(ctx, prefix)
	if err != nil {
		return nil, panelError("remote_list_failed", err.Error())
	}
	return buildRemoteObjectList(prefix, limit, objects), nil
}

func (m *Module) panelBackupTestTool() tool.Tool {
	return tool.Tool{
		Name: "panel.backup_remote.test", Title: "远端备份连通性测试",
		Desc: "上传并删除探针对象验证远端备份；需要审批",
		Risk: tool.RiskWrite, Idempotent: false, Timeout: 2 * time.Minute,
		Schema:   emptyPanelSchema(),
		Validate: validateEmptyPanelArgs,
		Call:     m.toolBackupTest,
	}
}

func (m *Module) toolBackupTest(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := validateEmptyPanelArgs(raw); err != nil {
		return nil, panelError("invalid_args", err.Error())
	}
	remote, err := m.remoteForTool()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := remote.TestConnection(ctx, remoteProbeKey()); err != nil {
		m.auditRemoteTest(ctx, remote.Name(), false)
		return nil, panelError("remote_backup_test_failed", err.Error())
	}
	m.auditRemoteTest(ctx, remote.Name(), true)
	return map[string]any{
		"ok": true, "provider": remote.Name(), "message": "连接成功，探针对象已删除",
	}, nil
}

func (m *Module) remoteForTool() (*backuppkg.Remote, error) {
	if m.deps.ConfigPath == "" {
		return nil, panelError("settings_unavailable", "panel config path is not wired")
	}
	remote, err := m.openRemote()
	if err != nil {
		_, code, msg := remoteSetupErrorInfo(err)
		return nil, panelError(code, msg)
	}
	return remote, nil
}

func (m *Module) auditRemoteTest(ctx context.Context, provider string, ok bool) {
	event := "settings.backup_remote.test_failed"
	if ok {
		event = "settings.backup_remote.tested"
	}
	audit.Emit(ctx, audit.Event{
		Event: event, Module: Name, Actor: approval.ActorFrom(ctx),
		Extra: map[string]any{
			"provider": provider, "tool": "panel.backup_remote.test", "ok": ok,
		},
	})
}

func (m *Module) panelUpdateStatusTool() tool.Tool {
	return tool.Tool{
		Name: "panel.update.status", Title: "面板更新状态",
		Desc: "读取当前版本与可用更新状态",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 10 * time.Second,
		Schema:   emptyPanelSchema(),
		Validate: validateEmptyPanelArgs,
		Call: func(_ context.Context, raw json.RawMessage) (any, error) {
			if err := validateEmptyPanelArgs(raw); err != nil {
				return nil, panelError("invalid_args", err.Error())
			}
			if m.deps.Update == nil {
				return nil, panelError("update_unavailable", "update checker is not wired")
			}
			return m.deps.Update.Status(), nil
		},
	}
}

func (m *Module) panelUpdateCheckTool() tool.Tool {
	return tool.Tool{
		Name: "panel.update.check", Title: "检查面板更新",
		Desc: "立即检查签名更新源（网络只读操作，30 秒超时）",
		Risk: tool.RiskRead, Idempotent: false, Timeout: 35 * time.Second,
		Schema:   emptyPanelSchema(),
		Validate: validateEmptyPanelArgs,
		Call:     m.toolUpdateCheck,
	}
}

func (m *Module) toolUpdateCheck(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := validateEmptyPanelArgs(raw); err != nil {
		return nil, panelError("invalid_args", err.Error())
	}
	if m.deps.Update == nil {
		return nil, panelError("update_unavailable", "update checker is not wired")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status, err := m.deps.Update.CheckNow(ctx)
	if err != nil {
		if _, code, msg, ok := updateCheckError(err); ok {
			return nil, panelError(code, msg)
		}
	}
	return status, nil
}
