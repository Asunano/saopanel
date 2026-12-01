package system

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"time"

	"saopanel/internal/core/approval"
	"saopanel/internal/core/registry"
	"saopanel/pkg/protocol"
	"saopanel/pkg/tool"
)

func (m *Module) Tools() []tool.Tool {
	return []tool.Tool{
		m.infoTool(),
		m.servicesTool(),
		m.serviceTool(),
		m.processesTool(),
		m.processKillTool(),
	}
}

func (m *Module) infoTool() tool.Tool {
	return tool.Tool{
		Name: "system.info", Title: "面板与主机基本信息",
		Desc: "返回面板版本、启动时间与 Go 运行时/主机架构信息（只读）",
		Risk: tool.RiskRead, Idempotent: true, Timeout: 5 * time.Second,
		Call: m.info,
	}
}

func (m *Module) servicesTool() tool.Tool {
	return tool.Tool{
		Name: protocol.SystemServicesTool, Title: "服务列表",
		Desc: "列出宿主 systemd 服务及其 active/enabled 状态（只读，无 systemd 时明确不可用）",
		Risk: tool.RiskRead, Idempotent: true, Timeout: protocol.SystemTimeout(protocol.SystemServicesTool),
		Schema: toolSchema(`"query":{"type":"string","maxLength":128},` +
			`"state":{"type":"string","enum":["all","active","inactive","failed","enabled","disabled"]},` +
			`"limit":{"type":"integer","minimum":1,"maximum":500}`),
		Validate: func(raw json.RawMessage) error {
			var req protocol.SystemServicesRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return err
			}
			return protocol.NormalizeServicesRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := systemToolGate(ctx); err != nil {
				return nil, err
			}
			var req protocol.SystemServicesRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return nil, err
			}
			if err := protocol.NormalizeServicesRequest(&req); err != nil {
				return nil, err
			}
			out, err := m.callTool(ctx, protocol.SystemServicesTool, req)
			if err != nil {
				return nil, err
			}
			return decodeResult[protocol.SystemServicesResult](out, "服务列表")
		},
	}
}

func (m *Module) serviceTool() tool.Tool {
	return tool.Tool{
		Name: protocol.SystemServiceTool, Title: "管理 systemd 服务",
		Desc: "启动/停止/重启/重载/启用/禁用服务；面板自身单元必须输入 unit 名确认",
		Risk: tool.RiskWrite, Timeout: protocol.SystemTimeout(protocol.SystemServiceTool),
		Schema: toolSchema(`"unit":{"type":"string","minLength":1,"maxLength":128},`+
			`"action":{"type":"string","enum":["start","stop","restart","reload","enable","disable"]},`+
			`"confirm":{"type":"string","maxLength":128}`, "unit", "action"),
		Validate: func(raw json.RawMessage) error {
			var req protocol.SystemServiceRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return err
			}
			return protocol.NormalizeServiceRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := systemToolGate(ctx); err != nil {
				return nil, err
			}
			var req protocol.SystemServiceRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return nil, err
			}
			if err := protocol.NormalizeServiceRequest(&req); err != nil {
				return nil, err
			}
			out, err := m.callTool(ctx, protocol.SystemServiceTool, req)
			if err != nil {
				return nil, err
			}
			return decodeResult[protocol.SystemServiceResult](out, "服务操作结果")
		},
	}
}

func (m *Module) processesTool() tool.Tool {
	return tool.Tool{
		Name: protocol.SystemProcessesTool, Title: "进程列表",
		Desc: "直接读取 /proc 的进程投影（PID/用户/RSS/CPU/命令行），最多 500 行",
		Risk: tool.RiskRead, Idempotent: true, Timeout: protocol.SystemTimeout(protocol.SystemProcessesTool),
		Schema: toolSchema(`"query":{"type":"string","maxLength":128},` +
			`"sort":{"type":"string","enum":["rss","cpu","pid"]},` +
			`"limit":{"type":"integer","minimum":1,"maximum":500}`),
		Validate: func(raw json.RawMessage) error {
			var req protocol.SystemProcessesRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return err
			}
			return protocol.NormalizeProcessesRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := systemToolGate(ctx); err != nil {
				return nil, err
			}
			var req protocol.SystemProcessesRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return nil, err
			}
			if err := protocol.NormalizeProcessesRequest(&req); err != nil {
				return nil, err
			}
			out, err := m.callTool(ctx, protocol.SystemProcessesTool, req)
			if err != nil {
				return nil, err
			}
			return decodeResult[protocol.SystemProcessesResult](out, "进程列表")
		},
	}
}

func (m *Module) processKillTool() tool.Tool {
	return tool.Tool{
		Name: protocol.SystemProcessKillTool, Title: "结束进程",
		Desc: "向非关键进程发送 SIGTERM；必须输入 PID 确认，拒绝 PID 1、内核线程、面板与 agent 自身",
		Risk: tool.RiskDestructive, Timeout: protocol.SystemTimeout(protocol.SystemProcessKillTool),
		Schema: toolSchema(`"pid":{"type":"integer","minimum":2},`+
			`"confirm":{"type":"string","minLength":1,"maxLength":20}`, "pid", "confirm"),
		Validate: func(raw json.RawMessage) error {
			var req protocol.SystemProcessKillRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return err
			}
			return protocol.NormalizeKillRequest(&req)
		},
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := systemToolGate(ctx); err != nil {
				return nil, err
			}
			var req protocol.SystemProcessKillRequest
			if err := decodeToolArgs(raw, &req); err != nil {
				return nil, err
			}
			if err := protocol.NormalizeKillRequest(&req); err != nil {
				return nil, err
			}
			out, err := m.callTool(ctx, protocol.SystemProcessKillTool, req)
			if err != nil {
				return nil, err
			}
			return decodeResult[protocol.SystemProcessKillResult](out, "进程操作结果")
		},
	}
}

func systemToolGate(ctx context.Context) error {
	switch approval.RoleFrom(ctx) {
	case "", "admin":
		return nil
	default:
		return protocol.SystemCoded(codeAdminRequired, "administrator role required")
	}
}

type infoResult struct {
	Panel panelInfo `json:"panel"`
	Host  hostInfo  `json:"host"`
}

type panelInfo struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	GoVersion string `json:"go_version"`
	UptimeSec int64  `json:"uptime_sec"`
	StartedAt string `json:"started_at"`
}

type hostInfo struct {
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	NumCPU     int    `json:"num_cpu"`
	Goroutines int    `json:"goroutines"`
	PID        int    `json:"pid"`
}

func (m *Module) info(context.Context, json.RawMessage) (any, error) {
	build := registry.BuildInfo{Version: "unknown", GoVersion: runtime.Version()}
	if m.reg != nil {
		build = m.reg.BuildInfo()
	}
	started := build.Started
	var uptime int64
	if !started.IsZero() {
		uptime = int64(time.Since(started).Seconds())
	}
	return infoResult{
		Panel: panelInfo{
			Version: build.Version, Commit: build.Commit, GoVersion: build.GoVersion,
			UptimeSec: uptime, StartedAt: started.UTC().Format(time.RFC3339),
		},
		Host: hostInfo{
			OS: runtime.GOOS, Arch: runtime.GOARCH, NumCPU: runtime.NumCPU(),
			Goroutines: runtime.NumGoroutine(), PID: os.Getpid(),
		},
	}, nil
}

func decodeToolArgs(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return protocol.SystemCoded(protocol.CodeSystemRequest, "请求包含多余 JSON 值")
		}
		return protocol.SystemCoded(protocol.CodeSystemRequest, err.Error())
	}
	return nil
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
