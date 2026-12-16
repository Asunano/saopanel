package agentapi

import "time"

// Inventory is the payload of GET /v1/inventory (§8.2). It is a dashboard
// summary and a read-only snapshot: it is never the source of truth, and a
// client must re-GET a single resource for its current `etag` before writing.
//
// P1 fills host, the filesystem-derived site/app counts and warnings only. The
// optional arrays are `omitempty` so "not requested" and "empty" are both
// absent: a client asks for `include=sites,apps` and treats a missing array as
// "nothing to show / not migrated", never as an empty collection it can rely on.
// counts is always present — 0 plus a warning means "not migrated/unavailable",
// not "confirmed empty".
type Inventory struct {
	NodeID          string           `json:"node_id"`
	AgentVersion    string           `json:"agent_version"`
	ProtocolVersion int              `json:"protocol_version"`
	GeneratedAt     time.Time        `json:"generated_at"`
	ETag            string           `json:"etag"`
	Host            Host             `json:"host"`
	Counts          Counts           `json:"counts"`
	Sites           []SiteSummary    `json:"sites,omitempty"`
	Apps            []AppSummary     `json:"apps,omitempty"`
	Services        *ServiceCounts   `json:"services,omitempty"`
	Containers      *ContainerCounts `json:"containers,omitempty"`
	Warnings        []Warning        `json:"warnings,omitempty"`
}

// Host is the host-level resource summary. It carries no path, socket, token or
// database name: the HTTP surface of a root-equivalent agent must not leak the
// machine's layout.
type Host struct {
	Hostname  string   `json:"hostname"`
	OS        string   `json:"os"`
	Arch      string   `json:"arch"`
	UptimeSec int64    `json:"uptime_sec"`
	CPU       HostCPU  `json:"cpu"`
	Mem       HostMem  `json:"mem"`
	Load      HostLoad `json:"load"`
	Disk      HostDisk `json:"disk"`
}

// HostCPU is the processor summary. UsagePct is 0 and WarmingUp is true only
// when the collector has never measured a percentage; once it has one, the
// value is always usable and Estimated says whether it is a short-window or
// carried-over reading (protocol.CPU).
type HostCPU struct {
	Model     string  `json:"model"`
	Cores     int     `json:"cores"`
	UsagePct  float64 `json:"usage_pct"`
	WarmingUp bool    `json:"warming_up,omitempty"`
	Estimated bool    `json:"estimated,omitempty"`
}

// HostMem is /proc/meminfo in kibibytes.
type HostMem struct {
	TotalKB uint64  `json:"total_kb"`
	UsedKB  uint64  `json:"used_kb"`
	UsedPct float64 `json:"used_pct"`
}

// HostLoad is /proc/loadavg. Procs is not part of the inventory contract.
type HostLoad struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
}

// HostDisk is the root filesystem fill level. Per-device IO is not part of the
// inventory contract.
type HostDisk struct {
	TotalKB uint64  `json:"total_kb"`
	UsedKB  uint64  `json:"used_kb"`
	UsedPct float64 `json:"used_pct"`
}

// Counts is the section counter. Every field is always serialised: a client
// renders "—" for a section whose count is 0 and whose warning code says the
// source is unavailable, and must not read 0 as proof that nothing exists.
type Counts struct {
	Sites      int `json:"sites"`
	Apps       int `json:"apps"`
	Databases  int `json:"databases"`
	CronTasks  int `json:"cron_tasks"`
	Services   int `json:"services"`
	Containers int `json:"containers"`
}

// SiteSummary is one site as inventory sees it. P1 counts rendered
// configuration files and nothing else, so only ID is set: name, domains,
// runtime, config_version, version and etag arrive when the agent parses the
// site store (P3+). Fabricating them here would make the panel show a version
// that no write precondition could match.
type SiteSummary struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Domains       []string `json:"domains,omitempty"`
	Runtime       string   `json:"runtime,omitempty"`
	ConfigVersion int      `json:"config_version,omitempty"`
	Version       int      `json:"version,omitempty"`
	ETag          string   `json:"etag,omitempty"`
	State         string   `json:"state,omitempty"`
}

// AppSummary is one installed application directory. P1 sets ID only; the
// running state is unknown until the agent owns the app registry (P3+).
type AppSummary struct {
	ID         string `json:"id"`
	AppVersion string `json:"app_version,omitempty"`
	State      string `json:"state,omitempty"`
	Unit       string `json:"unit,omitempty"`
	Version    int    `json:"version,omitempty"`
	ETag       string `json:"etag,omitempty"`
}

// ServiceCounts is the systemd summary (§9.8). P1 does not probe systemd, so
// the object appears only when `include=services` asks for it, always zeroed
// and always accompanied by the services_not_implemented warning.
type ServiceCounts struct {
	Systemd bool `json:"systemd"`
	Total   int  `json:"total"`
	Failed  int  `json:"failed"`
}

// ContainerCounts is the Docker summary (§9.9). P1 does not talk to the Docker
// socket, so the object appears only when `include=containers` asks for it,
// always zeroed and always accompanied by the containers_not_implemented
// warning.
type ContainerCounts struct {
	Total   int `json:"total"`
	Running int `json:"running"`
	Stopped int `json:"stopped"`
}

// Warning codes are part of the contract (§8.2): clients branch on Code and
// show Message to a human. A code is stable; adding one is a compatible change.
const (
	// WarningDatabaseNotMigrated: the agent has no database inventory yet, so
	// counts.databases is 0 because it is unknown, not because it is empty.
	WarningDatabaseNotMigrated = "database_not_migrated"
	// WarningCronNotMigrated: same for the scheduler.
	WarningCronNotMigrated = "cron_not_migrated"
	// WarningServicesNotImplemented: include=services was requested and P1
	// cannot probe systemd.
	WarningServicesNotImplemented = "services_not_implemented"
	// WarningContainersNotImplemented: include=containers was requested and P1
	// cannot talk to Docker.
	WarningContainersNotImplemented = "containers_not_implemented"
	// WarningSitesUnavailable: the site configuration directory exists but
	// could not be read; counts.sites is incomplete.
	WarningSitesUnavailable = "sites_unavailable"
	// WarningAppsUnavailable: the app directory could not be read.
	WarningAppsUnavailable = "apps_unavailable"
	// WarningHostUnavailable: the collector was not attached; only reachable
	// from a partially constructed agent (tests).
	WarningHostUnavailable = "host_unavailable"
)

// Warning is one degraded section (§8.2). Message is for humans and never
// contains a filesystem path, a token or a database name.
type Warning struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}
