package firewallinventory

import (
	"encoding/json"
	"strconv"
	"strings"
)

// nftExpression consumes one expr object. It returns a verdict name when the
// expr is an action and a Forward when it is a DNAT, so the caller does not
// need to know nft's JSON layout.
func nftExpression(rule *Rule, raw json.RawMessage) (string, *Forward) {
	var expr map[string]json.RawMessage
	if json.Unmarshal(raw, &expr) != nil || len(expr) == 0 {
		return "", nil
	}
	if value, ok := expr["match"]; ok {
		nftMatch(rule, value)
		return "", nil
	}
	if value, ok := expr["cmp"]; ok {
		nftMatch(rule, value)
		return "", nil
	}
	for _, key := range []string{"accept", "drop", "reject", "return", "continue"} {
		if _, ok := expr[key]; ok {
			return nftAction(key), nil
		}
	}
	for _, key := range []string{"jump", "goto"} {
		if value, ok := expr[key]; ok {
			return nftJump(key, value), nil
		}
	}
	if value, ok := expr["dnat"]; ok {
		return "dnat", nftDNAT(value)
	}
	if value, ok := expr["redirect"]; ok {
		return "redirect", nftRedirect(value)
	}
	for _, key := range []string{"snat", "masquerade"} {
		if _, ok := expr[key]; ok {
			return key, nil
		}
	}
	if _, ok := expr["log"]; ok {
		return "log", nil
	}
	if _, ok := expr["counter"]; ok {
		return "", nil
	}
	return "", nil
}

func nftAction(key string) string {
	switch key {
	case "accept":
		return "allow"
	case "drop":
		return "deny"
	default:
		return key
	}
}

func nftJump(key string, raw json.RawMessage) string {
	var obj struct {
		Target string `json:"target"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Target != "" {
		return key + ":" + obj.Target
	}
	return key
}

func nftMatch(rule *Rule, raw json.RawMessage) {
	var match struct {
		Op    string          `json:"op"`
		Left  json.RawMessage `json:"left"`
		Right json.RawMessage `json:"right"`
	}
	if json.Unmarshal(raw, &match) != nil {
		return
	}
	neg := strings.HasPrefix(match.Op, "!=") || match.Op == "not"
	var left map[string]json.RawMessage
	if json.Unmarshal(match.Left, &left) != nil {
		return
	}
	if value, ok := left["payload"]; ok {
		nftPayload(rule, value, match.Right, neg)
		return
	}
	if value, ok := left["meta"]; ok {
		nftMeta(rule, value, match.Right, neg)
	}
}

func nftPayload(rule *Rule, raw, right json.RawMessage, neg bool) {
	var payload struct {
		Protocol string `json:"protocol"`
		Field    string `json:"field"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return
	}
	protocol := strings.ToLower(payload.Protocol)
	field := strings.ToLower(payload.Field)
	value := nftValue(right)
	if neg {
		value = "! " + value
	}
	switch {
	case protocol == "tcp" || protocol == "udp" || protocol == "sctp" || protocol == "dccp":
		rule.Protocol = protocol
		if field == "dport" || field == "sport" {
			rule.Ports = value
		}
	case protocol == "ip" || protocol == "ip6":
		switch field {
		case "saddr":
			rule.Source = value
		case "daddr":
			rule.Destination = value
		}
	}
}

func nftMeta(rule *Rule, raw, right json.RawMessage, neg bool) {
	var meta struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return
	}
	value := nftValue(right)
	if neg {
		value = "! " + value
	}
	switch strings.ToLower(meta.Key) {
	case "l4proto":
		rule.Protocol = strings.ToLower(value)
	case "iifname", "iif":
		rule.InInterface = value
	case "oifname", "oif":
		rule.OutInterface = value
	}
}

// nftValue renders the right-hand side of a match: a scalar, a prefix, a range
// or a set, all of which nft uses for ports and addresses.
func nftValue(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
	}
	if trimmed[0] == '[' {
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) == nil {
			return joinNFT(values, ",")
		}
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return strings.Trim(trimmed, `"`)
	}
	if prefix, ok := obj["prefix"]; ok {
		var p struct {
			Addr string `json:"addr"`
			Len  int    `json:"len"`
		}
		if json.Unmarshal(prefix, &p) == nil && p.Addr != "" {
			return p.Addr + "/" + strconv.Itoa(p.Len)
		}
	}
	if rng, ok := obj["range"]; ok {
		var values []json.RawMessage
		if json.Unmarshal(rng, &values) == nil && len(values) == 2 {
			return nftValue(values[0]) + "-" + nftValue(values[1])
		}
	}
	if set, ok := obj["set"]; ok {
		var values []json.RawMessage
		if json.Unmarshal(set, &values) == nil {
			return joinNFT(values, ",")
		}
	}
	if val, ok := obj["val"]; ok {
		return nftValue(val)
	}
	return strings.Trim(trimmed, `"`)
}

func joinNFT(values []json.RawMessage, sep string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, nftValue(value))
	}
	return strings.Join(parts, sep)
}

func nftDNAT(raw json.RawMessage) *Forward {
	var dnat struct {
		Addr string      `json:"addr"`
		Port json.Number `json:"port"`
	}
	if json.Unmarshal(raw, &dnat) != nil {
		return nil
	}
	fwd := &Forward{DestinationIP: dnat.Addr, DestinationPort: dnat.Port.String()}
	if dnat.Port == "" {
		fwd.DestinationPort = ""
	}
	return fwd
}

func nftRedirect(raw json.RawMessage) *Forward {
	var redirect struct {
		Port json.Number `json:"port"`
	}
	if json.Unmarshal(raw, &redirect) != nil {
		return nil
	}
	return &Forward{DestinationIP: "local", DestinationPort: redirect.Port.String()}
}
