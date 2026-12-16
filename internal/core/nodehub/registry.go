package nodehub

// This file owns the durable side of the node table. The in-memory map in
// roster.go stays the live presence view; Registry is the panel database row
// behind it, so a panel restart keeps the nodes it has seen.
//
// Ownership rules (P1-5, docs/plan/13-P1-实施任务.md):
//   - the agent owns node_id and the machine facts it reports in Hello;
//   - the panel owns name, labels_json and mode, and Hello never overwrites
//     them;
//   - credential_* are written by later phases only, so P1 rows keep the empty
//     legacy values.
//
// All writes go through the single-connection *store.DB pool. SQLite serialises
// them; the 5s timeout keeps a Hello from blocking a WebSocket read loop
// forever if the filesystem stalls.
//
// The type and its reads live here; the write paths are split by
// responsibility into registry_load.go, registry_home.go, registry_create.go,
// registry_attach.go and registry_lifecycle.go, and the Hello URL guard into
// registry_addr.go.

import (
	"errors"
	"log/slog"
	"sort"
	"sync"
	"time"

	"saopanel/internal/core/store"
)

// Registry errors. The API layer maps them to HTTP; the hub uses the first two
// to decide whether a Hello may attach.
var (
	ErrNodeNotFound     = errors.New("node not found")
	ErrNodeExists       = errors.New("node already exists")
	ErrNodeRetired      = errors.New("node retired")
	ErrNodeRevoked      = errors.New("node revoked")
	ErrRegistryDisabled = errors.New("node registry is not wired")
)

const (
	nodeWriteTimeout = 5 * time.Second
	nodeTimeLayout   = time.RFC3339
)

// NodeRecord is one row of the panel nodes table. Empty strings stand for SQL
// NULL in the optional timestamp columns; keeping plain strings makes the
// struct comparable and the JSON projection a pure copy.
type NodeRecord struct {
	NodeID             string
	Name               string
	Hostname           string
	Status             string
	Mode               string
	Transport          string
	OS                 string
	Arch               string
	AgentVersion       string
	ProtocolVersion    int
	CredentialHash     string
	CredentialPrefix   string
	CredentialEpoch    int
	CredentialIssuedAt string
	EnrolledAt         string
	LastSeen           string
	LastSeenIP         string
	RevokedAt          string
	LabelsJSON         string
	CreatedAt          string
	UpdatedAt          string
	// P8-4 routing metadata (migration 0043). Transport above is the legacy
	// 0041 "how requests reach the agent" value; APITransport is the explicit
	// data-plane choice and EntryMode is the user entry.
	APITransport    string
	APICertSHA256   string
	APICertNotAfter int64
	EntryMode       string
	PublicURL       string
	// RelayHost is the independent Host a Relay-Panel is served on (0045).
	// Empty means the node has no Host entry; public_url alone is no longer an
	// entry because the master does not proxy a path prefix.
	RelayHost      string
	ControlPanelID string
	// WriterPanelID/WriterEpoch mirror node_writer_leases. The lease table is
	// authoritative; these are the list-view copy updated in the same
	// transaction. A release clears WriterPanelID but keeps WriterEpoch.
	WriterPanelID string
	WriterEpoch   int64
}

// Retired reports whether the row is in a terminal lifecycle state. A retired
// or revoked node may keep a row forever but must never attach again.
func (r NodeRecord) Retired() bool {
	return r.Status == "retired" || r.Status == "revoked"
}

// LastSeenTime parses the stored timestamp, returning the zero time when the
// node has never reported one (or an older row carries a non-RFC3339 value).
func (r NodeRecord) LastSeenTime() time.Time {
	return parseNodeTime(r.LastSeen)
}

func parseNodeTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(nodeTimeLayout, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// RegistryOptions are the fixed dependencies of Registry.
type RegistryOptions struct {
	DB     *store.DB
	Logger *slog.Logger
	Now    func() time.Time
}

// Registry is the panel-side node table: rows cached in memory after Load, with
// every write applied to SQLite first and the cache second.
type Registry struct {
	db  *store.DB
	log *slog.Logger
	now func() time.Time

	mu     sync.RWMutex
	rows   map[string]NodeRecord
	home   string
	loaded bool
}

// NewRegistry builds a registry. Load must run before the first read; without
// it the cache is empty and only nodes that attach afterwards are known.
func NewRegistry(o RegistryOptions) *Registry {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Registry{
		db:   o.DB,
		log:  o.Logger,
		now:  o.Now,
		rows: make(map[string]NodeRecord),
	}
}

// Get returns one cached row. A missing registry (nil receiver) is simply an
// unknown node, which lets callers avoid nil checks in read paths.
func (r *Registry) Get(id string) (NodeRecord, bool) {
	if r == nil {
		return NodeRecord{}, false
	}
	r.mu.RLock()
	rec, ok := r.rows[id]
	r.mu.RUnlock()
	return rec, ok
}

// List returns every cached row ordered by display name then id, matching the
// ordering GET /api/nodes has always used.
func (r *Registry) List() []NodeRecord {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]NodeRecord, 0, len(r.rows))
	for _, rec := range r.rows {
		out = append(out, rec)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].NodeID < out[j].NodeID
	})
	return out
}
