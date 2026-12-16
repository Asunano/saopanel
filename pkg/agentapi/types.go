// Package agentapi is the HTTP contract between the agent and its clients
// (docs/design/agent-api.md): envelopes, errors and the payloads of the
// read-only system endpoints.
//
// The types are plain JSON DTOs. internal/agentcore serves them; the panel's
// BFF decodes them. No behaviour lives here.
//
// Endpoint scope: P1 serves health, capabilities and inventory (inventory.go);
// P2a adds the read-only file browser (files.go) and log sources (logs.go).
// The envelope shape below is final, and adding an endpoint only adds types —
// neither side has to change when one lands.
package agentapi

import "time"

// APIVersion is the HTTP contract version: the /v1 path prefix. It is not the
// WSS protocol version (pkg/protocol.Version) and not the agent binary version
// (agent_version). A breaking change moves the prefix to /v2; /v1 may only grow
// optional fields, endpoints and error codes (§2.4).
const APIVersion = "v1"

// Domain names reported in Capabilities.Domains. Host is the P1 metrics
// surface; files and logs are the P2a read-only endpoints. A name is added here
// only together with the endpoints the panel would show for it.
const (
	DomainHost  = "host"
	DomainFiles = "files"
	DomainLogs  = "logs"
)

// Approval modes of one domain (§8.1, openapi DomainCapability.approval).
const (
	ApprovalRequiredForWrite       = "required_for_write"
	ApprovalRequiredForDestructive = "required_for_destructive"
	ApprovalNone                   = "none"
)

// Envelope is the only response shape (§5.1). ok, data, error and request_id
// are always present: data is null on failure, error is null on success, and
// the top-level request_id equals error.request_id.
//
// P1 simplification: `meta` is omitted. It carries audit_id and elapsed_ms,
// which P1 does not produce (no audit chain until P2). §5.1 clients must
// already tolerate fields they do not know, so adding meta later is additive —
// a client must not require it today.
type Envelope struct {
	OK        bool   `json:"ok"`
	Data      any    `json:"data"`
	Error     *Error `json:"error"`
	RequestID string `json:"request_id"`
}

// Error is the machine-readable failure (§5.1). Clients branch on Code only;
// Message is for humans and may be localised. Details is supplementary and must
// never carry a password, DSN, private key or token.
type Error struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Details   map[string]any `json:"details,omitempty"`
	RequestID string         `json:"request_id"`
}

// Health is the payload of GET /v1/health.
//
// P1 simplification: a healthy agent has nothing to report beyond itself — the
// node DB is opened before the listener starts and a failure stops the process —
// so `checks` and `api_version` from the OpenAPI Health schema are omitted and
// status is always "ok". started_at is the moment the listener was created and
// uptime_sec is measured from it.
type Health struct {
	Status          string    `json:"status"`
	NodeID          string    `json:"node_id"`
	AgentVersion    string    `json:"agent_version"`
	ProtocolVersion int       `json:"protocol_version"`
	StartedAt       time.Time `json:"started_at"`
	UptimeSec       int64     `json:"uptime_sec"`
}

// Capabilities is the payload of GET /v1/capabilities (§8.1). The panel reads
// it once after connect and caches it by ETag; it filters every page by
// Domains instead of probing endpoints.
//
// P1 declared `host`; P2a adds `files` and `logs`, P2b turns on the files write
// surface, and P3a adds the read-only site store, so Domains has exactly four
// entries (host, sites, files, logs) and files is the only one with Write set.
// legacy_tools and deprecated stay empty arrays (present, not null), and
// min_client_version is omitted until there is a client that must hold one.
type Capabilities struct {
	NodeID          string                      `json:"node_id"`
	AgentVersion    string                      `json:"agent_version"`
	APIVersion      string                      `json:"api_version"`
	ProtocolVersion int                         `json:"protocol_version"`
	GeneratedAt     time.Time                   `json:"generated_at"`
	ETag            string                      `json:"etag"`
	Domains         map[string]DomainCapability `json:"domains"`
	Limits          Limits                      `json:"limits"`
	Auth            AuthCapabilities            `json:"auth"`
	Clients         ClientPolicy                `json:"clients"`
	LegacyTools     []string                    `json:"legacy_tools"`
	Deprecated      []string                    `json:"deprecated"`
}

// DomainCapability is what one domain can do. Approval is one of the
// Approval* constants. Streaming lists the long-lived response kinds the domain
// serves; it is empty for a domain that answers synchronously only (`host` and
// `files` today) and `["sse"]` for the log reader.
type DomainCapability struct {
	Read      bool     `json:"read"`
	Write     bool     `json:"write"`
	LongTasks bool     `json:"long_tasks"`
	Streaming []string `json:"streaming"`
	Features  []string `json:"features"`
	Approval  string   `json:"approval"`
	Reason    string   `json:"reason,omitempty"`
}

// Limits publishes the sizes and gates a client must not guess (§2.6, §8.1).
// P1 publishes the four transport and job limits it enforces; P2a adds the
// bounds of the file and log reads and P2b the file write body. The values are
// the handlers' own constants, so a published limit and an enforced one cannot
// drift. A client must treat a missing limit as "not applicable yet", never as
// zero.
type Limits struct {
	MaxRequestBytes      int64 `json:"max_request_bytes"`
	MaxJSONResponseBytes int64 `json:"max_json_response_bytes"`
	MaxConcurrentJobs    int   `json:"max_concurrent_jobs"`
	MaxBatchConcurrency  int   `json:"max_batch_concurrency"`

	// File browsing and writing (§9.6): one content read is capped in bytes,
	// one PUT /v1/files/content body in bytes, and one directory listing in
	// entries (a listing over the cap sets has_more).
	MaxFileReadBytes  int64 `json:"max_file_read_bytes"`
	MaxFileWriteBytes int64 `json:"max_file_write_bytes"`
	MaxListEntries    int   `json:"max_list_entries"`

	// Log reading: lines per tail/query, bytes of one read, and the number of
	// tail streams one panel may hold per node.
	MaxLogLines   int   `json:"max_log_lines"`
	MaxLogBytes   int64 `json:"max_log_bytes"`
	MaxLogStreams int   `json:"max_log_streams"`
}

// AuthCapabilities describes the accepted credential types. Requests still
// authenticate with the static local-admin token only: no bearer JWT algorithms
// and no mTLS. Approval is separate from authentication and is true because
// every P2b file write must carry an Ed25519 approval token, which is what the
// files domain's required_for_write advertises.
type AuthCapabilities struct {
	Algorithms  []string `json:"algorithms"`
	Approval    bool     `json:"approval"`
	StaticToken bool     `json:"static_token"`
	MTLS        bool     `json:"mtls"`
}

// ClientPolicy is the multi-panel staging limit (plan 12 §3.1): the shape is
// final, P1–P5 still allow exactly one writing client.
type ClientPolicy struct {
	MaxClients   int  `json:"max_clients"`
	WriteClients int  `json:"write_clients"`
	MultiClient  bool `json:"multi_client"`
}
