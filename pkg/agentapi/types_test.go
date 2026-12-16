package agentapi

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// The tests in this file pin the wire format, not behaviour: pkg/agentapi has
// no logic, and its whole job is that both sides agree on tags. A rename here
// is a breaking change to the agent API (§2.4), so it must fail a test.

func fixedTime() time.Time { return time.Date(2026, 12, 4, 2, 54, 44, 0, time.UTC) }

func TestEnvelopeSuccessGolden(t *testing.T) {
	env := Envelope{
		OK:        true,
		Data:      Health{Status: "ok", NodeID: "n_7f3a", AgentVersion: "0.2.0", ProtocolVersion: 1, StartedAt: fixedTime(), UptimeSec: 86400},
		RequestID: "req_01J8Z3K4Q9",
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	// error is null (not absent), and no meta: P1 omits it (§5.1).

	want := `{"ok":true,"data":{"status":"ok","node_id":"n_7f3a","agent_version":"0.2.0",` +
		`"protocol_version":1,"started_at":"2026-12-04T02:54:44Z","uptime_sec":86400},` +
		`"error":null,"request_id":"req_01J8Z3K4Q9"}`
	if string(raw) != want {
		t.Fatalf("health envelope drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestEnvelopeErrorGolden(t *testing.T) {
	env := Envelope{
		Error: &Error{
			Code:      "token_invalid",
			Message:   "bearer token is not this node's local-admin token",
			RequestID: "req_01J8Z3K4Q9",
		},
		RequestID: "req_01J8Z3K4Q9",
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"ok":false,"data":null,"error":{"code":"token_invalid",` +
		`"message":"bearer token is not this node's local-admin token",` +
		`"request_id":"req_01J8Z3K4Q9"},"request_id":"req_01J8Z3K4Q9"}`
	if string(raw) != want {
		t.Fatalf("error envelope drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestErrorDetailsOmittedWhenEmpty(t *testing.T) {
	raw, err := json.Marshal(&Error{Code: "internal", Message: "boom", RequestID: "req_x"})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"code":"internal","message":"boom","request_id":"req_x"}`
	if string(raw) != want {
		t.Fatalf("error drifted: got %s, want %s", raw, want)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(mustMarshal(t, &Error{Code: "args_invalid", Details: map[string]any{"field": "id"}}), &m); err != nil {
		t.Fatal(err)
	}
	if string(m["details"]) != `{"field":"id"}` {
		t.Fatalf("details = %s", m["details"])
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// pinnedCapabilities is the representative document: three domains and every
// published limit, so a renamed tag or a dropped field fails one of the tests
// below instead of hiding behind a zero value.
func pinnedCapabilities() Capabilities {
	return Capabilities{
		NodeID:          "n_7f3a",
		AgentVersion:    "0.2.0",
		APIVersion:      APIVersion,
		ProtocolVersion: 1,
		GeneratedAt:     fixedTime(),
		ETag:            `"caps:n_7f3a:0.2.0"`,
		Domains: map[string]DomainCapability{
			DomainHost: {Read: true, Streaming: []string{}, Features: []string{"metrics"}, Approval: ApprovalNone},
			DomainFiles: {
				Read: true, Write: true, Streaming: []string{},
				Features: []string{"roots", "list", "stat", "content", "search",
					"write", "mkdir", "rename", "copy", "chmod", "delete", "trash", "restore",
					"upload", "download", "compress", "extract"},
				Approval: ApprovalRequiredForWrite,
			},
			DomainLogs: {
				Read: true, Streaming: []string{"sse"},
				Features: []string{"sources", "tail", "query", "summary", "errors", "audit"},
				Approval: ApprovalNone,
			},
		},
		Limits: Limits{
			MaxRequestBytes:      1 << 20,
			MaxJSONResponseBytes: 4 << 20,
			MaxConcurrentJobs:    4,
			MaxBatchConcurrency:  3,
			MaxFileReadBytes:     4 << 20,
			MaxFileWriteBytes:    4 << 20,
			MaxListEntries:       1000,
			MaxLogLines:          2000,
			MaxLogBytes:          4 << 20,
			MaxLogStreams:        4,
		},
		Auth:        AuthCapabilities{Algorithms: []string{}, Approval: true, StaticToken: true},
		Clients:     ClientPolicy{MaxClients: 1, WriteClients: 1},
		LegacyTools: []string{},
		Deprecated:  []string{},
	}
}

// topLevel unmarshals the document into its raw members so each test can pin
// only the part it owns.
func topLevel(t *testing.T, caps Capabilities) map[string]json.RawMessage {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(mustMarshal(t, caps), &top); err != nil {
		t.Fatal(err)
	}
	return top
}

func TestCapabilitiesKeysArePinned(t *testing.T) {
	top := topLevel(t, pinnedCapabilities())
	want := []string{"node_id", "agent_version", "api_version", "protocol_version",
		"generated_at", "etag", "domains", "limits", "auth", "clients", "legacy_tools", "deprecated"}
	for _, key := range want {
		if _, ok := top[key]; !ok {
			t.Fatalf("capabilities is missing %q", key)
		}
	}
	if len(top) != len(want) {
		t.Fatalf("capabilities has unexpected keys: got %d, want %d", len(top), len(want))
	}
	// Empty arrays must not degrade to null: a panel decoding into a slice
	// would otherwise have to special-case them.
	for _, key := range []string{"legacy_tools", "deprecated"} {
		if string(top[key]) != "[]" {
			t.Fatalf("%s = %s, want []", key, top[key])
		}
	}
	if APIVersion != "v1" {
		t.Fatalf("api_version = %q, want v1", APIVersion)
	}
}

func TestCapabilitiesWireDomains(t *testing.T) {
	top := topLevel(t, pinnedCapabilities())
	// The domain names are what the panel filters pages by, so each constant's
	// wire value is pinned here as well as in the agent.
	var domains map[string]DomainCapability
	if err := json.Unmarshal(top["domains"], &domains); err != nil {
		t.Fatal(err)
	}
	if len(domains) != 3 {
		t.Fatalf("domains = %v, want host, files and logs", domains)
	}
	// After P2, files is the only domain with Write set and the only one whose
	// writes are approval-gated. A read-only domain that starts claiming writes
	// would turn on a panel page the agent cannot serve.
	wantWrite := map[string]bool{"host": false, "files": true, "logs": false}
	wantApproval := map[string]string{
		"host":  ApprovalNone,
		"files": ApprovalRequiredForWrite,
		"logs":  ApprovalNone,
	}
	wantFeatures := map[string][]string{
		"host": {"metrics"},
		"files": {"roots", "list", "stat", "content", "search",
			"write", "mkdir", "rename", "copy", "chmod", "delete", "trash", "restore",
			"upload", "download", "compress", "extract"},
		"logs": {"sources", "tail", "query", "summary", "errors", "audit"},
	}
	for name, write := range wantWrite {
		d, ok := domains[name]
		if !ok || !d.Read || d.Write != write || d.LongTasks || d.Approval != wantApproval[name] {
			t.Fatalf("domain %q = %+v", name, d)
		}
		// The feature list is what the panel filters buttons by; an announced
		// route the agent lacks (or a served one it hides) is a UI bug.
		if !slices.Equal(d.Features, wantFeatures[name]) {
			t.Fatalf("domain %q features = %v, want %v", name, d.Features, wantFeatures[name])
		}
	}
	// files has no streaming kind, and the field must still encode as [].
	if d := domains["files"]; d.Streaming == nil {
		t.Fatal("files.streaming must be an empty array, not null")
	}
	// streaming is the transport kind from the contract enum (sse|websocket|
	// binary), not the feature name: `tail` stays in logs.features.
	if d := domains["logs"]; len(d.Streaming) != 1 || d.Streaming[0] != "sse" {
		t.Fatalf("logs.streaming = %v, want [sse]", d.Streaming)
	}
}

func TestCapabilitiesWireLimits(t *testing.T) {
	top := topLevel(t, pinnedCapabilities())
	// A client reads limits by name; a typo would silently keep a default.
	var limits map[string]float64
	if err := json.Unmarshal(top["limits"], &limits); err != nil {
		t.Fatal(err)
	}
	want := map[string]float64{
		"max_request_bytes":       1 << 20,
		"max_json_response_bytes": 4 << 20,
		"max_concurrent_jobs":     4,
		"max_batch_concurrency":   3,
		"max_file_read_bytes":     4 << 20,
		"max_file_write_bytes":    4 << 20,
		"max_list_entries":        1000,
		"max_log_lines":           2000,
		"max_log_bytes":           4 << 20,
		"max_log_streams":         4,
	}
	if len(limits) != len(want) {
		t.Fatalf("limits keys = %v, want %v", limits, want)
	}
	for key, value := range want {
		if got, ok := limits[key]; !ok || got != value {
			t.Fatalf("limits[%q] = %v (present %v), want %v", key, got, ok, value)
		}
	}
}

func TestCapabilitiesDomainShape(t *testing.T) {
	// Every domain shares one shape; a test that lists every JSON key of the
	// nested object is what catches a tag typo in the panel's decoder.
	raw := mustMarshal(t, DomainCapability{Read: true, Streaming: []string{}, Features: []string{}, Approval: ApprovalNone})
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"read", "write", "long_tasks", "streaming", "features", "approval"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("domain capability is missing %q", key)
		}
	}
	// reason is optional and must stay absent when empty.
	if _, ok := m["reason"]; ok {
		t.Fatal("reason must be omitted when empty")
	}
}
