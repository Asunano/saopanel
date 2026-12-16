package mcp

// The result encoders: one shape for a tool's answer, one for a refusal.

import (
	"encoding/json"
	"net/http"
	"strings"
)

func successResult(data any) map[string]any {
	text, err := json.Marshal(data)
	if err != nil {
		text = []byte(`"tool returned unprintable data"`)
	}
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": string(text)}},
		"isError": false,
	}
}

func errorResult(message string) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": message}},
		"isError": true,
	}
}

// permissionResult keeps the stable code machine-readable and in the text, so
// both an MCP client and a human reading the transcript see the same refusal.
func permissionResult(code, message string) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": code + ": " + message}},
		"isError": true,
		"code":    code,
	}
}

func version(v string) string {
	if strings.TrimSpace(v) == "" {
		return "unknown"
	}
	return v
}

func writeRPC(w http.ResponseWriter, status int, body rpcResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
