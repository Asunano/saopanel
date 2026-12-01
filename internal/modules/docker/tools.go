package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	"saopanel/internal/core/approval"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

type toolArgs struct {
	ID        string `json:"id,omitempty"`
	Project   string `json:"project,omitempty"`
	Reference string `json:"reference,omitempty"`
	Tail      int    `json:"tail,omitempty"`
	All       bool   `json:"all,omitempty"`
	Query     string `json:"q,omitempty"`
	State     string `json:"state,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
	Confirm   string `json:"confirm,omitempty"`
	Force     bool   `json:"force,omitempty"`
}

func parseToolArgs(raw json.RawMessage) (toolArgs, error) {
	var args toolArgs
	if len(bytes.TrimSpace(raw)) == 0 {
		return args, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&args); err != nil {
		return args, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return args, errors.New("请求包含多余 JSON 值")
		}
		return args, err
	}
	return args, nil
}

func (a toolArgs) request(action string) protocol.DockerManageRequest {
	return protocol.DockerManageRequest{
		Action: action, ID: a.ID, Project: a.Project, Reference: a.Reference,
		Tail: a.Tail, All: a.All, Query: a.Query, State: a.State, Limit: a.Limit, Offset: a.Offset,
		Confirm: a.Confirm, Force: a.Force,
	}
}

// Tools returns the fixed Docker tool set. A disabled module publishes none,
// which is the spec's "whole block disabled" requirement.
func (m *Module) Tools() []tool.Tool {
	if !m.enabled() {
		return nil
	}
	return []tool.Tool{
		m.toolDescriptor("docker.ps", "容器列表", "列出宿主 Docker 容器（只读）",
			tool.RiskRead, protocol.DockerActionPS,
			toolSchema(`"all":{"type":"boolean"},`+listProps+`,"state":`+stateProp)),
		m.toolDescriptor("docker.inspect", "容器详情", "读取容器的安全投影，不返回环境变量（只读）",
			tool.RiskRead, protocol.DockerActionInspect, idSchema()),
		m.toolDescriptor("docker.start", "启动容器", "启动一个白名单内容器（写入）",
			tool.RiskWrite, protocol.DockerActionStart, idSchema()),
		m.toolDescriptor("docker.stop", "停止容器", "停止一个白名单内容器（写入）",
			tool.RiskWrite, protocol.DockerActionStop, idSchema()),
		m.toolDescriptor("docker.restart", "重启容器", "重启一个白名单内容器（写入）",
			tool.RiskWrite, protocol.DockerActionRestart, idSchema()),
		m.toolDescriptor("docker.rm", "删除容器", "删除一个白名单内容器；必须输入容器名确认",
			tool.RiskDestructive, protocol.DockerActionRemove,
			toolSchema(idProp+`,`+confirmProp+`,`+forceProp, "id", "confirm")),
		m.toolDescriptor("docker.logs", "容器日志", "读取 stdout+stderr，最多 512 KiB（只读）",
			tool.RiskRead, protocol.DockerActionLogs,
			toolSchema(idProp+`,"tail":{"type":"integer","minimum":1,"maximum":5000}`, "id")),
		m.toolDescriptor("docker.stats", "容器资源", "读取一次 stats 快照，60 秒缓存（只读）",
			tool.RiskRead, protocol.DockerActionStats, idSchema()),
		m.toolDescriptor("docker.images", "镜像列表", "列出宿主 Docker 镜像（只读）",
			tool.RiskRead, protocol.DockerActionImages, toolSchema(listProps)),
		m.toolDescriptor("docker.pull", "拉取镜像", "拉取一个镜像引用（写入）",
			tool.RiskWrite, protocol.DockerActionPull,
			toolSchema(`"reference":{"type":"string","minLength":1,"maxLength":255}`, "reference")),
		m.toolDescriptor("docker.prune", "清理镜像", "清理悬空镜像；必须输入 PRUNE 确认",
			tool.RiskDestructive, protocol.DockerActionPrune,
			toolSchema(confirmProp, "confirm")),
		m.toolDescriptor("docker.networks", "网络列表", "列出 Docker 网络及连接容器（只读）",
			tool.RiskRead, protocol.DockerActionNetworks, toolSchema(listProps)),
		m.toolDescriptor("docker.compose.up", "启动 Compose 项目", "启动项目内已停止容器，不重建（写入）",
			tool.RiskWrite, protocol.DockerActionComposeUp,
			toolSchema(projectProp+`,`+confirmProp, "project", "confirm")),
		m.toolDescriptor("docker.compose.down", "停止 Compose 项目", "停止项目内运行容器，不删除（破坏性）",
			tool.RiskDestructive, protocol.DockerActionComposeDown,
			toolSchema(projectProp+`,`+confirmProp, "project", "confirm")),
	}
}

func (m *Module) toolDescriptor(name, title, desc string, risk tool.Risk, action string, schema json.RawMessage) tool.Tool {
	return tool.Tool{
		Name: name, Title: title, Desc: desc, Risk: risk,
		Idempotent: risk == tool.RiskRead,
		Timeout:    dockerctl.Timeout(action),
		Schema:     schema,
		Validate: func(raw json.RawMessage) error {
			args, err := parseToolArgs(raw)
			if err != nil {
				return err
			}
			req := args.request(action)
			return dockerctl.NormalizeManageRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := dockerToolGate(ctx); err != nil {
				return nil, err
			}
			args, err := parseToolArgs(raw)
			if err != nil {
				return nil, err
			}
			req := args.request(action)
			if err := dockerctl.NormalizeManageRequest(&req); err != nil {
				return nil, err
			}
			return m.executeRequest(ctx, req)
		},
	}
}

// dockerToolGate matches the security module's AI rule: browser calls carry the
// session role, while the AI loop runs as a panel subsystem with an empty role
// acting for the signed-in administrator. An explicit non-admin role is denied.
func dockerToolGate(ctx context.Context) error {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return nil
	default:
		return dockerctl.Coded(protocol.CodeDockerNotAllowed, "administrator role required")
	}
}

const (
	idProp      = `"id":{"type":"string","minLength":1,"maxLength":128,"description":"容器 id 或名称"}`
	projectProp = `"project":{"type":"string","minLength":1,"maxLength":128,"description":"Compose 项目名"}`
	confirmProp = `"confirm":{"type":"string","minLength":1,"maxLength":256,"description":"输入名称或 PRUNE 确认"}`
	forceProp   = `"force":{"type":"boolean","description":"强制删除"}`
	listProps   = `"q":{"type":"string","maxLength":128,` +
		`"description":"名称/镜像/ID 搜索"},` +
		`"limit":{"type":"integer","minimum":0,"maximum":500},` +
		`"offset":{"type":"integer","minimum":0,"maximum":1000000}`
	stateProp = `{"type":"string","enum":["all","running","stopped"]}`
)

func idSchema() json.RawMessage {
	return toolSchema(idProp, "id")
}

func noArgsSchema() json.RawMessage {
	return toolSchema("")
}

func toolSchema(properties string, required ...string) json.RawMessage {
	if required == nil {
		required = []string{}
	}
	req, _ := json.Marshal(required)
	body := `{"type":"object","additionalProperties":false,"properties":{` +
		properties + `},"required":` + string(req) + `}`
	return json.RawMessage(body)
}
