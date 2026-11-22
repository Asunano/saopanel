package site

// The assistant's certificate surface. status is read-only; issue, renew and
// settings are writes, so the AI loop asks a human before they run and the
// approval id travels into the audit event.

import (
	"context"
	"encoding/json"

	"saopanel/pkg/tool"
)

func (m *Module) sslStatusTool() tool.Tool {
	return tool.Tool{
		Name: "site.ssl.status", Title: "证书状态", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "读取站点证书的域名、到期时间、状态和最近错误；不返回私钥",
		Schema: json.RawMessage(siteIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			view, err := m.Certificate(ctx, in.ID)
			if err != nil {
				return nil, err
			}
			return map[string]any{"cert": view}, nil
		},
	}
}

func (m *Module) sslIssueTool() tool.Tool {
	return tool.Tool{
		Name: "site.ssl.issue", Title: "签发证书", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "先用 HTTP-01 签发证书，再渲染 HTTPS 配置；需要 security.acme.email",
		Schema: json.RawMessage(siteIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			view, err := m.IssueCertificate(ctx, in.ID, "ai", "site.ssl.issue")
			if err != nil {
				return nil, err
			}
			return map[string]any{"cert": view}, nil
		},
	}
}

func (m *Module) sslRenewTool() tool.Tool {
	return tool.Tool{
		Name: "site.ssl.renew", Title: "续期证书", Risk: tool.RiskWrite, Idempotent: false,
		Desc:   "续期证书；只替换证书并 reload，不生成新的配置版本",
		Schema: json.RawMessage(siteIDSchema),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			view, err := m.RenewCertificate(ctx, in.ID, "ai", "site.ssl.renew")
			if err != nil {
				return nil, err
			}
			return map[string]any{"cert": view}, nil
		},
	}
}

func (m *Module) sslSettingsTool() tool.Tool {
	return tool.Tool{
		Name: "site.ssl.settings", Title: "证书设置", Risk: tool.RiskWrite, Idempotent: true,
		Desc: "设置强制 HTTPS 和 HSTS；HSTS 默认关闭",
		Schema: json.RawMessage(`{"type":"object","required":["id","force_https","hsts"],"properties":{
			"id":{"type":"string"},
			"force_https":{"type":"boolean"},
			"hsts":{"type":"boolean"}}}`),
		Call: func(ctx context.Context, raw json.RawMessage) (any, error) {
			var in struct {
				ID         string `json:"id"`
				ForceHTTPS bool   `json:"force_https"`
				HSTS       bool   `json:"hsts"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			view, err := m.UpdateCertificateSettings(ctx, in.ID, in.ForceHTTPS, in.HSTS,
				"ai", "site.ssl.settings")
			if err != nil {
				return nil, err
			}
			return map[string]any{"cert": view}, nil
		},
	}
}
