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
	ID            string   `json:"id,omitempty"`
	Name          string   `json:"name,omitempty"`
	Project       string   `json:"project,omitempty"`
	Reference     string   `json:"reference,omitempty"`
	Image         string   `json:"image,omitempty"`
	Ports         []string `json:"ports,omitempty"`
	Env           []string `json:"env,omitempty"`
	Binds         []string `json:"binds,omitempty"`
	BindRoot      string   `json:"bind_root,omitempty"`
	Restart       string   `json:"restart,omitempty"`
	Cmd           []string `json:"cmd,omitempty"`
	Tail          int      `json:"tail,omitempty"`
	All           bool     `json:"all,omitempty"`
	Query         string   `json:"q,omitempty"`
	State         string   `json:"state,omitempty"`
	Limit         int      `json:"limit,omitempty"`
	Offset        int      `json:"offset,omitempty"`
	Confirm       string   `json:"confirm,omitempty"`
	Force         bool     `json:"force,omitempty"`
	Driver        string   `json:"driver,omitempty"`
	YAML          string   `json:"yaml,omitempty"`
	ProjectDir    string   `json:"project_dir,omitempty"`
	Pull          bool     `json:"pull,omitempty"`
	RemoveVolumes bool     `json:"remove_volumes,omitempty"`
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
	if action == protocol.DockerActionCreate {
		// create carries its fields in Spec; leaving Name on the envelope would
		// be rejected as a field that does not belong to the action.
		return protocol.DockerManageRequest{
			Action: action,
			Spec: &protocol.DockerCreateSpec{
				Image: a.Image, Name: a.Name, Ports: a.Ports, Env: a.Env,
				Binds: a.Binds, BindRoot: a.BindRoot, Restart: a.Restart, Cmd: a.Cmd,
			},
		}
	}
	return protocol.DockerManageRequest{
		Action: action, ID: a.ID, Name: a.Name, Project: a.Project, Reference: a.Reference,
		Tail: a.Tail, All: a.All, Query: a.Query, State: a.State, Limit: a.Limit, Offset: a.Offset,
		Confirm: a.Confirm, Force: a.Force, Driver: a.Driver,
		YAML: a.YAML, ProjectDir: a.ProjectDir, Pull: a.Pull,
		RemoveVolumes: a.RemoveVolumes,
	}
}

// Tools returns the fixed Docker tool set. A disabled module publishes none,
// which is the spec's "whole block disabled" requirement. The list is split by
// area so each function stays inside the line budget.
func (m *Module) Tools() []tool.Tool {
	if !m.enabled() {
		return nil
	}
	tools := m.containerTools()
	tools = append(tools, m.imageTools()...)
	tools = append(tools, m.storageTools()...)
	return append(tools, m.composeTools()...)
}

func (m *Module) containerTools() []tool.Tool {
	return []tool.Tool{
		m.toolDescriptor("docker.ps", "容器列表", "列出宿主 Docker 容器（只读）",
			tool.RiskRead, protocol.DockerActionPS,
			toolSchema(`"all":{"type":"boolean"},`+listProps+`,"state":`+stateProp)),
		m.toolDescriptor("docker.inspect", "容器详情", "读取容器的安全投影，不返回环境变量（只读）",
			tool.RiskRead, protocol.DockerActionInspect, idSchema()),
		m.toolDescriptor("docker.create", "创建容器",
			"用已存在的镜像创建并启动一个容器；名字必须命中容器白名单，挂载只接受面板 www/data 绝对路径或以 bind_root 为根的相对路径（写入）",
			tool.RiskWrite, protocol.DockerActionCreate, createSchema()),
		m.toolDescriptor("docker.rename", "重命名容器", "重命名一个白名单内容器；应用托管的容器不能改名（写入）",
			tool.RiskWrite, protocol.DockerActionRename, toolSchema(idProp+`,`+nameProp, "id", "name")),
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
	}
}

func (m *Module) imageTools() []tool.Tool {
	return []tool.Tool{
		m.toolDescriptor("docker.images", "镜像列表", "列出宿主 Docker 镜像（只读）",
			tool.RiskRead, protocol.DockerActionImages, toolSchema(listProps)),
		m.toolDescriptor("docker.pull", "拉取镜像", "拉取一个镜像引用（写入）",
			tool.RiskWrite, protocol.DockerActionPull,
			toolSchema(`"reference":{"type":"string","minLength":1,"maxLength":255}`, "reference")),
		m.toolDescriptor("docker.image_tag", "标记镜像", "给镜像加一个新引用 repo:tag（写入）",
			tool.RiskWrite, protocol.DockerActionImageTag,
			toolSchema(`"source":{"type":"string","minLength":1,"maxLength":255},`+
				`"target":{"type":"string","minLength":1,"maxLength":255}`, "source", "target")),
		m.toolDescriptor("docker.image_push", "推送镜像",
			"推送到镜像仓库；地址必须带仓库主机，使用 daemon 已有凭据（写入）",
			tool.RiskWrite, protocol.DockerActionImagePush,
			toolSchema(`"reference":{"type":"string","minLength":1,"maxLength":255}`, "reference")),
		m.toolDescriptor("docker.image_save", "导出镜像",
			"把镜像导出成 tar 放到面板目录，供页面下载（写入）",
			tool.RiskWrite, protocol.DockerActionImageSave,
			toolSchema(`"reference":{"type":"string","minLength":1,"maxLength":255}`, "reference")),
		m.toolDescriptor("docker.prune", "清理镜像", "清理悬空镜像；必须输入 PRUNE 确认",
			tool.RiskDestructive, protocol.DockerActionPrune,
			toolSchema(confirmProp, "confirm")),
	}
}

func (m *Module) storageTools() []tool.Tool {
	return []tool.Tool{
		m.toolDescriptor("docker.networks", "网络列表", "列出 Docker 网络及连接容器（只读）",
			tool.RiskRead, protocol.DockerActionNetworks, toolSchema(listProps)),
		m.toolDescriptor("docker.volumes", "存储卷列表", "列出命名存储卷及挂载点（只读）",
			tool.RiskRead, protocol.DockerActionVolumes, toolSchema(listProps)),
		m.toolDescriptor("docker.volume_create", "创建存储卷", "创建一个 local 驱动的命名卷（写入）",
			tool.RiskWrite, protocol.DockerActionVolumeCreate, toolSchema(nameProp, "name")),
		m.toolDescriptor("docker.volume_rm", "删除存储卷", "删除一个命名卷；必须输入卷名确认（破坏性）",
			tool.RiskDestructive, protocol.DockerActionVolumeRemove,
			toolSchema(idProp+`,`+confirmProp+`,`+forceProp, "id", "confirm")),
		m.toolDescriptor("docker.network_create", "创建网络", "创建一个 bridge 网络（写入）",
			tool.RiskWrite, protocol.DockerActionNetworkCreate,
			toolSchema(nameProp+`,`+driverProp, "name")),
		m.toolDescriptor("docker.network_rm", "删除网络", "删除一个网络；必须输入网络名确认（破坏性）",
			tool.RiskDestructive, protocol.DockerActionNetworkRemove,
			toolSchema(idProp+`,`+confirmProp, "id", "confirm")),
	}
}

func (m *Module) composeTools() []tool.Tool {
	return []tool.Tool{
		m.toolDescriptor("docker.compose.save", "保存 Compose 项目",
			"保存 compose 文件到面板目录并 up -d；privileged、host 命名空间、docker.sock、宿主 bind 等高风险配置允许保存并在结果 warnings 中提示（写入）",
			tool.RiskWrite, protocol.DockerActionComposeSave, composeSaveSchema()),
		m.toolDescriptor("docker.compose.apply", "启动 Compose 项目文件",
			"用已保存的 compose 文件 up -d，可重建容器（写入）",
			tool.RiskWrite, protocol.DockerActionComposeApply, toolSchema(projectProp, "project")),
		m.toolDescriptor("docker.compose.logs", "Compose 日志",
			"读取项目最近 tail 行日志（只读）",
			tool.RiskRead, protocol.DockerActionComposeLogs,
			toolSchema(projectProp+`,"tail":{"type":"integer","minimum":1,"maximum":5000}`, "project")),
		m.toolDescriptor("docker.compose.remove", "删除 Compose 项目",
			"down --remove-orphans 并删除面板里的 compose 文件；可选删卷，必须输入项目名确认（破坏性）",
			tool.RiskDestructive, protocol.DockerActionComposeRemove,
			toolSchema(projectProp+`,`+confirmProp+`,`+
				`"remove_volumes":{"type":"boolean","description":"同时删除匿名卷"}`, "project", "confirm")),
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
			if action == protocol.DockerActionInspect {
				// The detail is a container read, so it resolves the allowlist
				// exactly like the HTTP route; executeRequest's inspect case
				// would describe a container this panel does not manage.
				return m.managedContainer(ctx, req.ID)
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
	idProp    = `"id":{"type":"string","minLength":1,"maxLength":128,"description":"容器 id 或名称"}`
	nameProp  = `"name":{"type":"string","maxLength":128,"description":"容器名；创建时留空自动生成，重命名时必填"}`
	imageProp = `"image":{"type":"string","minLength":1,"maxLength":255,"description":"镜像引用，需先拉取"}`
	portsProp = `"ports":{"type":"array","maxItems":32,"items":{"type":"string","maxLength":64},` +
		`"description":"端口映射，如 8080:80 或 127.0.0.1:8080:80"}`
	envProp = `"env":{"type":"array","maxItems":64,"items":{"type":"string","maxLength":4096},` +
		`"description":"环境变量 KEY=VALUE"}`
	bindsProp = `"binds":{"type":"array","maxItems":32,"items":{"type":"string","maxLength":512},` +
		`"description":"挂载 源:容器路径。源为绝对路径时只能位于面板 www/data 下；源为相对路径（含 data、./data 这类裸名字）时相对 bind_root 解析，如 data:/var/lib/x 表示 <bind_root>/data，不是命名卷"}`
	bindRootProp = `"bind_root":{"type":"string","maxLength":512,` +
		`"description":"相对挂载解析到的宿主根目录；留空为 <面板根>/docker/binds/<容器名>。不能是 /、/var/run、/proc、/sys、/dev"}`
	restartProp = `"restart":{"type":"string","enum":["","no","always","unless-stopped","on-failure"],` +
		`"description":"重启策略"}`
	cmdProp = `"cmd":{"type":"array","maxItems":32,"items":{"type":"string","maxLength":4096},` +
		`"description":"覆盖镜像 CMD，按 argv 传，不经过 shell"}`
	projectProp = `"project":{"type":"string","minLength":1,"maxLength":128,"description":"Compose 项目名"}`
	driverProp  = `"driver":{"type":"string","enum":["","bridge"],"description":"网络驱动，只支持 bridge"}`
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

func composeSaveSchema() json.RawMessage {
	return toolSchema(projectProp+`,`+
		`"yaml":{"type":"string","minLength":1,"maxLength":131072,`+
		`"description":"compose.yaml 内容"},`+
		`"project_dir":{"type":"string","maxLength":1024,`+
		`"description":"可选的自定义项目绝对目录；空表示默认目录"},`+
		`"pull":{"type":"boolean","description":"启动前先 compose pull；pull 失败不 up"}`,
		"project", "yaml")
}

func createSchema() json.RawMessage {
	return toolSchema(imageProp+`,`+nameProp+`,`+portsProp+`,`+envProp+`,`+bindsProp+`,`+
		bindRootProp+`,`+restartProp+`,`+cmdProp, "image")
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
