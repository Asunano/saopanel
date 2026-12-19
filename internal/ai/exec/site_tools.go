package exec

// The site write tools: preview a configuration, create a site, re-apply an
// existing one and issue its certificate. Every write goes through the agent's
// own site routes, which render, run nginx -t and roll the file back on
// failure, so "rollback" is the agent's transaction rather than a second
// implementation here.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/tool"
)

func (r *Runner) sitePreviewTool() tool.Tool {
	return tool.Tool{
		Name: "site.preview", Title: "预览站点配置", Risk: tool.RiskRead, Idempotent: true,
		PathParams: []string{"root"},
		Desc:       "按给定域名/类型/上游渲染 nginx 配置但不写入（等价 POST /v1/sites/preview）。建站前先用它确认配置。",
		Schema:     json.RawMessage(siteSchema),
		Call: r.run("site", "site.preview", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a siteArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if err := checkSiteShape(a.siteFields); err != nil {
				return nil, err
			}
			id, err := siteIDArg(a.ID, a.Domains)
			if err != nil {
				return nil, err
			}
			a.ID = id
			out, err := r.call(ctx, "POST", "/v1/sites/preview", a.create(), nil, time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteCreateTool() tool.Tool {
	return tool.Tool{
		Name: "site.create", Title: "创建站点", Risk: tool.RiskWrite,
		PathParams: []string{"root"},
		Desc:       "创建静态/PHP/反代站点：写站点记录、渲染配置、nginx -t 并 reload，失败自动回滚（POST /v1/sites）。",
		Schema:     json.RawMessage(siteSchema),
		Call: r.run("site", "site.create", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a siteArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			if err := checkSiteShape(a.siteFields); err != nil {
				return nil, err
			}
			id, err := siteIDArg(a.ID, a.Domains)
			if err != nil {
				return nil, err
			}
			a.ID = id
			// POST /v1/sites asserts "this id is free" with If-None-Match: *;
			// without it the agent answers 428 and the approval is wasted.
			out, err := r.callWithHeader(ctx, "POST", "/v1/sites", a.create(),
				approval("sites.create", "write"), 2*time.Minute,
				http.Header{"If-None-Match": {"*"}})
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteApplyTool() tool.Tool {
	return tool.Tool{
		Name: "site.apply", Title: "应用站点配置", Risk: tool.RiskWrite,
		PathParams: []string{"root"},
		Desc:       "用给定字段整体替换已有站点并 reload nginx（PUT /v1/sites/{id}，内部按 expected_version 防并发）。",
		Schema: json.RawMessage(`{"type":"object","required":["id","domains"],"properties":{
				"id":{"type":"string"},"name":{"type":"string"},
				"domains":{"type":"array","items":{"type":"string"}},
				"root":{"type":"string"},"runtime":{"type":"string","enum":["static","php","proxy"]},
				"php_version":{"type":"string"},"upstream":{"type":"string"},"category":{"type":"string"},
				"tls":{"type":"boolean"},"force_https":{"type":"boolean"},"hsts":{"type":"boolean"},
				"listen":{"type":"integer"}}}`),
		Call: r.run("site", "site.apply", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a siteApplyArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("id", a.ID)
			if err != nil {
				return nil, err
			}
			if err := checkSiteShape(a.siteFields); err != nil {
				return nil, err
			}
			version, err := r.siteVersion(ctx, id)
			if err != nil {
				return nil, err
			}
			body := agentapi.SiteUpdate{SiteCreate: a.create(), ExpectedVersion: &version}
			out, err := r.call(ctx, "PUT", "/v1/sites/"+id, body,
				approval("sites.update", "write"), 2*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteCertTool() tool.Tool {
	return tool.Tool{
		Name: "site.cert.issue", Title: "申请站点证书", Risk: tool.RiskWrite,
		Desc: "为站点已绑定的域名或 IP 申请/续期证书并 reload（POST /v1/sites/{id}/certificates）。名称取自站点记录；IP 证书使用 ACME shortlived（约 6 天），节点会自动在到期前续期。",
		Schema: json.RawMessage(`{"type":"object","required":["id","email"],"properties":{
				"id":{"type":"string"},"email":{"type":"string","description":"ACME 账户邮箱"},
				"directory":{"type":"string","description":"ACME directory，测试 CA 才需要"}}`),
		Call: r.run("site", "site.cert.issue", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a siteCertArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("id", a.ID)
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Email) == "" {
				return nil, fmt.Errorf("args_invalid: email is required")
			}
			out, err := r.call(ctx, "POST", "/v1/sites/"+id+"/certificates",
				agentapi.SiteCertificateIssue{Email: strings.TrimSpace(a.Email), Directory: a.Directory},
				approval("sites.certificate.issue", "write"), 5*time.Minute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
