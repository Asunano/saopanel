package exec

// The agent's error envelope: the failure code and the whitelisted details a
// model needs to act on, bounded so a config dump never reaches the prompt.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"saopanel/internal/ai/agentlink"
)

func TestDecodeEnvelopeKeepsBoundedDetails(t *testing.T) {
	_, err := decodeEnvelope(agentlink.Response{Status: http.StatusConflict, Body: conflictBody(t)})
	var f *agentlink.Failure
	if !errors.As(err, &f) {
		t.Fatalf("decodeEnvelope = %v, want *agentlink.Failure", err)
	}
	if f.Code != "version_conflict" || f.Status != http.StatusConflict {
		t.Fatalf("failure = %+v", f)
	}
	// The model can act on the conflict only if the details survive.
	for _, want := range []string{"hint=", `resource="sites/shop"`, "current_version=4",
		`current_etag="\"v4\""`, "expected_version=3", `field="version"`, `reason="stale"`} {
		if !strings.Contains(f.Msg, want) {
			t.Fatalf("failure message lost %q: %s", want, f.Msg)
		}
	}
	// The whitelist and the byte budget keep a config dump out of the prompt.
	if strings.Contains(f.Msg, "hunter2") || strings.Contains(f.Msg, "nginx_output") {
		t.Fatalf("non-whitelisted detail leaked: %s", f.Msg)
	}
	summary := detailsOf(t, f.Msg)
	if len(summary) > failureDetailsLimit {
		t.Fatalf("details summary is %d bytes, want <= %d", len(summary), failureDetailsLimit)
	}

	assertFailureDetailsBudget(t)
	assertPlainFailureKeepsMessage(t)
}

// conflictBody is the agent's version-conflict envelope, with one whitelisted
// key and one key that must never survive.
func conflictBody(t *testing.T) []byte {
	t.Helper()
	long := strings.Repeat("x", 4096)
	body, err := json.Marshal(map[string]any{
		"ok": false,
		"error": map[string]any{
			"code": "version_conflict", "message": "the site changed",
			"details": map[string]any{
				"hint": long, "resource": "sites/shop", "current_version": 4,
				"current_etag": `"v4"`, "expected_version": 3, "field": "version",
				"reason": "stale", "password": "hunter2", "nginx_output": long,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// assertFailureDetailsBudget checks the renderer itself: seven long values
// cannot add up to more than 1 KiB, and a key outside the whitelist is never
// rendered.
func assertFailureDetailsBudget(t *testing.T) {
	t.Helper()
	full := map[string]any{}
	for _, key := range failureDetailKeys {
		full[key] = strings.Repeat(key, 64)
	}
	full["password"] = "hunter2"
	bounded := failureDetails(full)
	if len(bounded) > failureDetailsLimit {
		t.Fatalf("failureDetails = %d bytes, want <= %d", len(bounded), failureDetailsLimit)
	}
	if strings.Contains(bounded, "hunter2") || strings.Contains(bounded, "password=") {
		t.Fatalf("whitelist leaked: %s", bounded)
	}
	if got := failureDetails(map[string]any{"hint": "check the id", "token": "t"}); got != `hint="check the id"` {
		t.Fatalf("failureDetails = %q", got)
	}
	if got := failureDetails(nil); got != "" {
		t.Fatalf("failureDetails(nil) = %q", got)
	}
}

// assertPlainFailureKeepsMessage checks that a refusal without details keeps
// the agent's message untouched.
func assertPlainFailureKeepsMessage(t *testing.T) {
	t.Helper()
	plain := []byte(`{"ok":false,"error":{"code":"site_not_found","message":"no site"}}`)
	_, err := decodeEnvelope(agentlink.Response{Status: http.StatusNotFound, Body: plain})
	var f *agentlink.Failure
	if !errors.As(err, &f) || f.Msg != "no site" {
		t.Fatalf("plain failure = %+v", err)
	}
}

// detailsOf returns the "(details: ...)" summary of one failure message.
func detailsOf(t *testing.T, msg string) string {
	t.Helper()
	const marker = " (details: "
	i := strings.LastIndex(msg, marker)
	if i < 0 || !strings.HasSuffix(msg, ")") {
		t.Fatalf("message has no details summary: %s", msg)
	}
	return msg[i+len(marker) : len(msg)-1]
}
