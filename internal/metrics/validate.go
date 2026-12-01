package metrics

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/url"
	"strings"
)

var ruleMetrics = map[string]bool{
	"cpu": true, "mem": true, "disk": true,
	"load1": true, "load5": true, "load15": true,
}

var ruleOperators = map[string]bool{"gt": true, "gte": true, "lt": true, "lte": true}
var severities = map[string]bool{"info": true, "warning": true, "critical": true}

// NormalizeRuleInput fills defaults and rejects a rule the evaluator cannot
// interpret. It also de-duplicates channel ids.
func NormalizeRuleInput(in *RuleInput) error {
	if in == nil {
		return coded("monitor_rule_invalid", "规则不能为空")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return coded("monitor_rule_invalid", "规则名称长度必须在 1..80")
	}
	in.NodeID = strings.TrimSpace(in.NodeID)
	if len(in.NodeID) > 128 {
		return coded("monitor_rule_invalid", "node_id 过长")
	}
	in.Metric = strings.ToLower(strings.TrimSpace(in.Metric))
	if !ruleMetrics[in.Metric] {
		return coded("monitor_rule_invalid", "metric 必须是 cpu/mem/disk/load1/load5/load15")
	}
	in.Operator = strings.ToLower(strings.TrimSpace(in.Operator))
	if !ruleOperators[in.Operator] {
		return coded("monitor_rule_invalid", "operator 必须是 gt/gte/lt/lte")
	}
	if math.IsNaN(in.Threshold) || math.IsInf(in.Threshold, 0) {
		return coded("monitor_rule_invalid", "threshold 必须是有限数字")
	}
	if in.DurationSec < 0 || in.DurationSec > 86400 {
		return coded("monitor_rule_invalid", "duration_sec 必须在 0..86400")
	}
	in.Severity = strings.ToLower(strings.TrimSpace(in.Severity))
	if in.Severity == "" {
		in.Severity = "warning"
	}
	if !severities[in.Severity] {
		return coded("monitor_rule_invalid", "severity 必须是 info/warning/critical")
	}
	if len(in.ChannelIDs) > 20 {
		return coded("monitor_rule_invalid", "最多关联 20 个通知渠道")
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(in.ChannelIDs))
	for _, id := range in.ChannelIDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) > 64 {
			return coded("monitor_rule_invalid", "channel id 非法")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	in.ChannelIDs = out
	return nil
}

// NormalizeChannelInput validates the only v1 channel kind, webhook.
func NormalizeChannelInput(in *ChannelInput) error {
	if in == nil {
		return coded("monitor_channel_invalid", "通知渠道不能为空")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return coded("monitor_channel_invalid", "渠道名称长度必须在 1..80")
	}
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	if in.Kind == "" {
		in.Kind = "webhook"
	}
	if in.Kind != "webhook" {
		return coded("monitor_channel_invalid", "v1 只支持 webhook 通知")
	}
	in.URL = strings.TrimSpace(in.URL)
	if err := ValidateWebhookURL(in.URL); err != nil {
		return coded("monitor_channel_invalid", err.Error())
	}
	return nil
}

// ValidateWebhookURL blocks SSRF-prone targets. HTTPS is allowed; plain HTTP is
// only allowed for a loopback test endpoint.
func ValidateWebhookURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("webhook URL 无法解析")
	}
	if u.User != nil || u.Fragment != "" {
		return fmt.Errorf("webhook URL 不允许用户信息或片段")
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && loopbackHost(host):
		return nil
	default:
		return fmt.Errorf("webhook 只允许 HTTPS；HTTP 仅限 loopback 测试地址")
	}
}

func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// NewID returns a compact random id with a stable prefix.
func NewID(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return prefix + "-fallback"
	}
	return prefix + "-" + hex.EncodeToString(b[:])
}

// Coded is an error with a stable code used by module HTTP/AI layers.
type CodedError struct {
	CodeName string
	Msg      string
}

func (e *CodedError) Error() string { return e.Msg }
func (e *CodedError) Code() string  { return e.CodeName }

func coded(code, msg string) error { return &CodedError{CodeName: code, Msg: msg} }

// CodeError is the exported constructor for module boundaries.
func CodeError(code, msg string) error { return coded(code, msg) }

// CodeOf returns a CodedError's code, or "".
func CodeOf(err error) string {
	if e, ok := err.(*CodedError); ok {
		return e.CodeName
	}
	return ""
}
