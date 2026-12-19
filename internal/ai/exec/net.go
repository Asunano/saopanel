package exec

// Network diagnostic skills: ping/tcp/http probes and DNS lookup against the
// agent's /v1/net surface, plus the existing loopback site probe. The agent is
// the authority on SSRF/metadata blocking; this layer only validates shape,
// bounds and query/path encoding before any call.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	"saopanel/pkg/tool"
)

const (
	netHostMaxLen   = 253
	netURLMaxLen    = 2048
	netTimeoutMinMS = 1000
	netTimeoutMaxMS = 10000
	netProbePath    = "/v1/net/probe"
	netDNSPath      = "/v1/net/dns"
)

type netPingArgs struct {
	Host      string `json:"host"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type netTCPArgs struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type netHTTPArgs struct {
	URL       string `json:"url"`
	Method    string `json:"method,omitempty"`
	TimeoutMS *int   `json:"timeout_ms,omitempty"`
}

type netDNSArgs struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

const netPingSchema = `{"type":"object","required":["host"],"properties":{
	"host":{"type":"string","description":"主机名或 IP（不含空格/协议，不以 - 开头）"},
	"timeout_ms":{"type":"integer","minimum":1000,"maximum":10000,"description":"超时毫秒，1000..10000"}}}`

const netTCPSchema = `{"type":"object","required":["host","port"],"properties":{
	"host":{"type":"string","description":"主机名或 IP"},
	"port":{"type":"integer","minimum":1,"maximum":65535},
	"timeout_ms":{"type":"integer","minimum":1000,"maximum":10000}}}`

const netHTTPSchema = `{"type":"object","required":["url"],"properties":{
	"url":{"type":"string","description":"http/https 绝对 URL"},
	"method":{"type":"string","enum":["GET","HEAD"],"description":"默认 GET"},
	"timeout_ms":{"type":"integer","minimum":1000,"maximum":10000}}}`

const netDNSSchema = `{"type":"object","required":["name"],"properties":{
	"name":{"type":"string","description":"要解析的域名"},
	"type":{"type":"string","enum":["A","AAAA","CNAME","MX","TXT","NS"],"description":"记录类型，默认 A"}}}`

func (r *Runner) netTools() []tool.Tool {
	return []tool.Tool{
		r.netPingTool(), r.netTCPTool(), r.netHTTPTool(), r.netDNSTool(), r.siteProbeTool(),
	}
}

// netHostArg rejects shell/URL injection shapes while allowing hostnames, IPv4
// and IPv6 literals (including a zone suffix).
func netHostArg(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("args_invalid: %s is required", field)
	}
	if len(v) > netHostMaxLen {
		return "", fmt.Errorf("args_invalid: %s is longer than %d bytes", field, netHostMaxLen)
	}
	if strings.HasPrefix(v, "-") {
		return "", fmt.Errorf("args_invalid: %s must not start with '-'", field)
	}
	for _, c := range v {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == ':' || c == '_' || c == '-'
		if !ok {
			return "", fmt.Errorf("args_invalid: %s contains invalid characters", field)
		}
	}
	return v, nil
}

func netTimeoutArg(p *int) error {
	if p == nil {
		return nil
	}
	if *p < netTimeoutMinMS || *p > netTimeoutMaxMS {
		return fmt.Errorf("args_invalid: timeout_ms must be between %d and %d", netTimeoutMinMS, netTimeoutMaxMS)
	}
	return nil
}

func netHTTPURLArg(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("args_invalid: url is required")
	}
	if len(v) > netURLMaxLen || hasControl(v) || strings.ContainsAny(v, " \t\r\n") {
		return "", fmt.Errorf("args_invalid: url is invalid or too long")
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("args_invalid: url must be an absolute http/https URL without userinfo")
	}
	if _, err := netHostArg("url host", u.Hostname()); err != nil {
		return "", err
	}
	if !utf8.ValidString(v) {
		return "", fmt.Errorf("args_invalid: url must be valid UTF-8")
	}
	return v, nil
}

func (r *Runner) netPingTool() tool.Tool {
	return tool.Tool{
		Name: "net.ping", Title: "Ping 主机", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "从节点对目标主机执行 ping 探测（POST /v1/net/probe，kind=ping），只读诊断。",
		Schema: json.RawMessage(netPingSchema),
		Call: r.run("net", "net.ping", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a netPingArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			host, err := netHostArg("host", a.Host)
			if err != nil {
				return nil, err
			}
			if err := netTimeoutArg(a.TimeoutMS); err != nil {
				return nil, err
			}
			body := map[string]any{"kind": "ping", "host": host}
			if a.TimeoutMS != nil {
				body["timeout_ms"] = *a.TimeoutMS
			}
			out, err := r.call(ctx, "POST", netProbePath, body, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) netTCPTool() tool.Tool {
	return tool.Tool{
		Name: "net.tcp_check", Title: "TCP 端口探测", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "从节点探测目标 host:port 的 TCP 连通性（POST /v1/net/probe，kind=tcp）。",
		Schema: json.RawMessage(netTCPSchema),
		Call: r.run("net", "net.tcp_check", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a netTCPArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			host, err := netHostArg("host", a.Host)
			if err != nil {
				return nil, err
			}
			if a.Port < 1 || a.Port > 65535 {
				return nil, fmt.Errorf("args_invalid: port must be between 1 and 65535")
			}
			if err := netTimeoutArg(a.TimeoutMS); err != nil {
				return nil, err
			}
			body := map[string]any{"kind": "tcp", "host": host, "port": a.Port}
			if a.TimeoutMS != nil {
				body["timeout_ms"] = *a.TimeoutMS
			}
			out, err := r.call(ctx, "POST", netProbePath, body, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) netHTTPTool() tool.Tool {
	return tool.Tool{
		Name: "net.http_probe", Title: "HTTP 探测", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "从节点对 URL 发起 GET/HEAD 探测（POST /v1/net/probe，kind=http）。不带自定义头/Cookie/body，最多跟随有限重定向。",
		Schema: json.RawMessage(netHTTPSchema),
		Call: r.run("net", "net.http_probe", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a netHTTPArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			target, err := netHTTPURLArg(a.URL)
			if err != nil {
				return nil, err
			}
			method := strings.ToUpper(strings.TrimSpace(a.Method))
			if method == "" {
				method = "GET"
			}
			if method != "GET" && method != "HEAD" {
				return nil, fmt.Errorf("args_invalid: method must be GET or HEAD")
			}
			if err := netTimeoutArg(a.TimeoutMS); err != nil {
				return nil, err
			}
			body := map[string]any{"kind": "http", "url": target, "method": method}
			if a.TimeoutMS != nil {
				body["timeout_ms"] = *a.TimeoutMS
			}
			out, err := r.call(ctx, "POST", netProbePath, body, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) netDNSTool() tool.Tool {
	return tool.Tool{
		Name: "net.dns", Title: "DNS 查询", Risk: tool.RiskRead, Idempotent: true,
		Desc:   "从节点解析域名（GET /v1/net/dns?name=&type=），type 支持 A/AAAA/CNAME/MX/TXT/NS。",
		Schema: json.RawMessage(netDNSSchema),
		Call: r.run("net", "net.dns", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a netDNSArgs
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			name, err := netHostArg("name", a.Name)
			if err != nil {
				return nil, err
			}
			rec := strings.ToUpper(strings.TrimSpace(a.Type))
			if rec == "" {
				rec = "A"
			}
			switch rec {
			case "A", "AAAA", "CNAME", "MX", "TXT", "NS":
			default:
				return nil, fmt.Errorf("args_invalid: type must be A, AAAA, CNAME, MX, TXT or NS")
			}
			q := url.Values{"name": {name}, "type": {rec}}
			out, err := r.call(ctx, "GET", withQuery(netDNSPath, q), nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}

func (r *Runner) siteProbeTool() tool.Tool {
	return tool.Tool{
		Name: "site.probe", Title: "站点探测", Risk: tool.RiskRead, Idempotent: true,
		Desc: "从节点回环地址探测站点是否可达（POST /v1/sites/{id}/probe），返回状态码/耗时。",
		Schema: json.RawMessage(`{"type":"object","required":["id"],"properties":{
			"id":{"type":"string","description":"站点标识（通常就是域名，如 www.baidu.com）"}}}`),
		Call: r.run("site", "site.probe", func(ctx context.Context, raw json.RawMessage) (any, error) {
			var a struct {
				ID string `json:"id"`
			}
			if err := decodeArgs(raw, &a); err != nil {
				return nil, argsErr(err)
			}
			id, err := idSegment("id", a.ID)
			if err != nil {
				return nil, err
			}
			out, err := r.call(ctx, "POST", "/v1/sites/"+id+"/probe", nil, nil, timeMinute)
			if err != nil {
				return nil, err
			}
			return dataObject(out), nil
		}),
	}
}
