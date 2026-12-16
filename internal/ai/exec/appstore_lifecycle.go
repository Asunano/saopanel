package exec

// Appstore lifecycle skills (P0 WS-C): installed ledger reads, uninstall and
// the node lifecycle actions, plus the signed index refresh. Existing catalog
// and install tools stay in appstore.go. Action names and approval tools are
// the agent's exact contract (api_apps_write.go).

import (
	"context"
	"encoding/json"
	"time"

	"saopanel/pkg/tool"
)

const (
	appstoreApplyTimeout    = 2 * time.Minute
	appIDMaxLen             = 128
	appstoreIDSchema        = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"应用 id，取自 appstore.catalog 或 appstore.installed"}}}`
	appstoreEmptySchema     = `{"type":"object","properties":{}}`
	appstoreUninstallSchema = `{"type":"object","required":["id"],"properties":{"id":{"type":"string","description":"已安装应用 id"},"keep_data":{"type":"boolean","description":"卸载时保留应用数据，默认 true"}}}`
)

type appIDArgs struct {
	ID string `json:"id"`
}

type appUninstallArgs struct {
	ID       string `json:"id"`
	KeepData *bool  `json:"keep_data,omitempty"`
}

func (r *Runner) appstoreLifecycleTools() []tool.Tool {
	return []tool.Tool{
		r.appstoreInstalledTool(), r.appstoreGetTool(), r.appstoreUninstallTool(),
		r.appstoreActionTool("appstore.start", "启动应用", "启动一个已安装应用（POST /v1/apps/{id}/start，202 返回 job_id）。", "start", "apps.lifecycle"),
		r.appstoreActionTool("appstore.stop", "停止应用", "停止一个已安装应用（POST /v1/apps/{id}/stop，202 返回 job_id）。", "stop", "apps.lifecycle"),
		r.appstoreActionTool("appstore.restart", "重启（重载）应用", "重载一个已安装应用的配置与进程（POST /v1/apps/{id}/reload，202 返回 job_id）；节点动作字为 reload。", "reload", "apps.lifecycle"),
		r.appstoreActionTool("appstore.upgrade", "升级应用", "升级一个已安装应用到商店索引版本（POST /v1/apps/{id}/upgrade，202 返回 job_id）。", "upgrade", "apps.install"),
		r.appstoreRefreshTool(),
	}
}

func (r *Runner) appstoreReadTool(name, title, desc string, build func(json.RawMessage) (string, error)) tool.Tool {
	return tool.Tool{Name: name, Title: title, Risk: tool.RiskRead, Idempotent: true, Desc: desc,
		Schema: json.RawMessage(appstoreIDSchema),
		Call: r.run("appstore", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			path, err := build(raw)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "GET", path, nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}

func (r *Runner) appstoreInstalledTool() tool.Tool {
	return tool.Tool{Name: "appstore.installed", Title: "已安装应用列表", Risk: tool.RiskRead, Idempotent: true,
		Desc: "列出节点已安装应用及其状态（GET /v1/apps）。", Schema: json.RawMessage(appstoreEmptySchema),
		Call: r.run("appstore", "appstore.installed", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "GET", "/v1/apps", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}

func (r *Runner) appstoreGetTool() tool.Tool {
	return r.appstoreReadTool("appstore.get", "读取已安装应用",
		"读取一个已安装应用的记录与状态（GET /v1/apps/{id}）。", appIDPath)
}

func appIDPath(raw json.RawMessage) (string, error) {
	var a appIDArgs
	if err := decodeArgs(raw, &a); err != nil {
		return "", argsErr(err)
	}
	id, err := pathIDArg("id", a.ID, appIDMaxLen)
	if err != nil {
		return "", err
	}
	return "/v1/apps/" + id, nil
}

func (r *Runner) appstoreUninstallTool() tool.Tool {
	return tool.Tool{Name: "appstore.uninstall", Title: "卸载应用", Risk: tool.RiskWrite,
		Desc:   "卸载一个已安装应用（POST /v1/apps/{id}/uninstall，202 返回 job_id）；keep_data 默认 true，confirm 自动为应用 id。",
		Schema: json.RawMessage(appstoreUninstallSchema),
		Call: r.run("appstore", "appstore.uninstall", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a appUninstallArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := pathIDArg("id", a.ID, appIDMaxLen)
			if err != nil {
				return nil, err
			}
			keep := true
			if a.KeepData != nil {
				keep = *a.KeepData
			}
			body := struct {
				KeepData bool   `json:"keep_data"`
				Confirm  string `json:"confirm"`
			}{KeepData: keep, Confirm: id}
			out, err := r.call(ctx, "POST", "/v1/apps/"+id+"/uninstall", body, approval("apps.install", "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}

func (r *Runner) appstoreActionTool(name, title, desc, action, approvalTool string) tool.Tool {
	return tool.Tool{Name: name, Title: title, Risk: tool.RiskWrite, Desc: desc,
		Schema: json.RawMessage(appstoreIDSchema),
		Call: r.run("appstore", name, func(ctx context.Context, raw json.RawMessage) (any, error) {
			path, err := appIDPath(raw)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", path+"/"+action, map[string]any{}, approval(approvalTool, "write"), timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}

func (r *Runner) appstoreRefreshTool() tool.Tool {
	return tool.Tool{Name: "appstore.refresh", Title: "刷新应用索引", Risk: tool.RiskWrite,
		Desc:   "同步刷新签名的应用商店索引（POST /v1/apps/index/refresh）；源未配置时返回 appstore_index_unconfigured。",
		Schema: json.RawMessage(appstoreEmptySchema),
		Call: r.run("appstore", "appstore.refresh", func(ctx context.Context, raw json.RawMessage) (any, error) {
			if err := decodeArgs(raw, &struct{}{}); err != nil {
				return nil, argsErr(err)
			}
			out, err := r.call(ctx, "POST", "/v1/apps/index/refresh", map[string]any{}, approval("appstore.index", "write"), appstoreApplyTimeout)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		})}
}
