package agentapi

import "encoding/json"

// LogSource is one registered log the agent will read. ID is the only handle a
// client sends; a source is never a path, so a request cannot name an arbitrary
// file.
//
// Kind is "file" for the log files scanned under the data root. The journal
// kind is intentionally absent from P2a.
//
// SiteID and Stream are set only for a site log whose name carries them:
// <site>.access.log and <site>.error.log. They are display and filter metadata
// (the site log page keeps the sources whose SiteID is its site), never a path
// and never an input the server trusts.
type LogSource struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	SiteID string `json:"site_id,omitempty"`
	Stream string `json:"stream,omitempty"`
}

// LogSources is the payload of GET /v1/logs/sources. Sources is always an
// array (never null), sorted by ID.
type LogSources struct {
	Sources []LogSource `json:"sources"`
}

// LogTail is the payload of GET /v1/logs/tail: the last lines of one source
// and the file size they end at. Lines is always an array.
type LogTail struct {
	Source string   `json:"source"`
	Lines  []string `json:"lines"`
	Count  int      `json:"count"`
	Size   int64    `json:"size"`
}

// LogQuery is the payload of GET /v1/logs/query: the same bounded tail window,
// filtered by a case-sensitive substring. Grep is echoed so a client can
// correlate a rendered result with its request.
type LogQuery struct {
	Source string   `json:"source"`
	Grep   string   `json:"grep"`
	Lines  []string `json:"lines"`
	Count  int      `json:"count"`
	Size   int64    `json:"size"`
}

// LogCounter is one ranked row of an access-log summary. The aggregate is
// bounded, so a value outside the top rows may be missing or slightly
// undercounted; it is a display ranking, not an audit total.
type LogCounter struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// LogHour is one UTC hour bucket of an access-log summary.
type LogHour struct {
	Hour     string `json:"hour"`
	Requests int    `json:"requests"`
	Bytes    int64  `json:"bytes"`
}

// LogSummary is the payload of GET /v1/logs/summary. It describes one bounded
// tail window, never a whole file: Window is the requested byte window echoed
// for display, Lines is how many lines were actually read.
type LogSummary struct {
	Source     string         `json:"source"`
	Window     int64          `json:"window"`
	Lines      int            `json:"lines"`
	Status     map[string]int `json:"status"`
	TopURLs    []LogCounter   `json:"top_urls"`
	TopIPs     []LogCounter   `json:"top_ips"`
	Hours      []LogHour      `json:"hours"`
	UserAgents []LogCounter   `json:"user_agents"`
}

// LogErrorBucket is one fingerprint group of error/warning lines. Sample is
// the first line that produced the fingerprint.
type LogErrorBucket struct {
	Fingerprint string `json:"fingerprint"`
	Count       int    `json:"count"`
	Sample      string `json:"sample"`
}

// LogErrorBuckets is the payload of GET /v1/logs/errors: the error/warning
// lines of one bounded tail, grouped by fingerprint, biggest group first.
type LogErrorBuckets struct {
	Source  string           `json:"source"`
	Buckets []LogErrorBucket `json:"buckets"`
}

// AuditRow is one record of the agent's own hash chain. Detail is the stored
// detail_json passed through as raw JSON, so the client decides how to render
// it; the agent never re-shapes an audit payload.
//
// Actor and Target are omitted when empty (a chain event without one), which
// is why the web type marks them optional.
type AuditRow struct {
	ID       int64           `json:"id"`
	TS       string          `json:"ts"`
	Actor    string          `json:"actor,omitempty"`
	Event    string          `json:"event"`
	Target   string          `json:"target,omitempty"`
	Detail   json.RawMessage `json:"detail"`
	PrevHash string          `json:"prev_hash"`
	Hash     string          `json:"hash"`
}

// AuditArchive is one monthly archive of aged-out rows. P2c does not archive on
// the agent (retention is a local policy the panel does not drive), so the
// endpoint always answers with an empty list; the type is the wire contract the
// panel-side page already renders.
type AuditArchive struct {
	Month    string `json:"month"`
	File     string `json:"file"`
	Bytes    int64  `json:"bytes"`
	Modified string `json:"modified"`
}

// AuditPage is the payload of GET /v1/logs/audit: one page of the chain,
// newest id first. Items and Archives are always arrays. RetentionDays is the
// agent's fixed default retention window, reported for display.
type AuditPage struct {
	Items         []AuditRow     `json:"items"`
	Total         int            `json:"total"`
	Page          int            `json:"page"`
	Size          int            `json:"size"`
	RetentionDays int            `json:"retention_days"`
	ArchiveDir    string         `json:"archive_dir"`
	Archives      []AuditArchive `json:"archives"`
}
