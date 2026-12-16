package exec

// Appstore skills: list the installable catalogue and install one app. An
// install is a node job (202), so the tool answers the job id; the operator
// follows it on the applications page or with jobs.read.

import (
	"context"
	"encoding/json"
	"strings"

	"saopanel/pkg/tool"
)

type appInstallArgs struct {
	ID string `json:"id"`
}

func (r *Runner) appstoreTools() []tool.Tool {
	return []tool.Tool{
		{
			Name: "appstore.catalog", Title: "应用商店目录", Risk: tool.RiskRead, Idempotent: true,
			Desc:   "列出节点可安装的应用（id/名称/版本/能力），安装前用它确认 id（GET /v1/apps/catalog）。",
			Schema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"按 id 或名称过滤"}}}`),
			Call: r.run("appstore", "appstore.catalog", func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a struct {
					Query string `json:"query,omitempty"`
				}
				if err := decodeArgs(raw, &a); err != nil {
					return nil, argsErr(err)
				}
				out, err := r.call(ctx, "GET", "/v1/apps/catalog", nil, nil, timeMinute)
				if err != nil {
					return nil, err
				}
				return dataObject(out), nil
			}),
		},
		{
			Name: "appstore.install", Title: "安装应用", Risk: tool.RiskWrite,
			Desc: "在节点上安装一个应用商店程序并排队执行（POST /v1/apps/{id}/install，202 返回 job_id）。",
			Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
				"id":{"type":"string","description":"应用 id，取自 appstore.catalog"}}}`),
			Call: r.run("appstore", "appstore.install", func(ctx context.Context, raw json.RawMessage) (any, error) {
				var a appInstallArgs
				if err := decodeArgs(raw, &a); err != nil {
					return nil, argsErr(err)
				}
				id, err := idSegment("id", a.ID)
				if err != nil {
					return nil, err
				}
				// install has no body; an empty JSON object keeps the agent's
				// strict decoder happy on an endpoint that accepts none.
				out, err := r.call(ctx, "POST", "/v1/apps/"+strings.TrimSpace(id)+"/install",
					map[string]any{}, approval("apps.install", "write"), timeMinute)
				if err != nil {
					return nil, err
				}
				return dataObject(out), nil
			}),
		},
	}
}
