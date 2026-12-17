// Package protocol is the only contract shared by the control plane and the
// agent: handshake frames, heartbeat, tool execution requests and metric
// payloads.
//
// Neither side may import the other's packages — api ↔ agentcore communicate
// exclusively through these types (`make lint-arch` enforces it from M0-2).
//
// Framing: one JSON object per WebSocket text message. Every frame carries a
// "type"; the payload lives in the matching field. Unknown types are ignored
// by both sides so a newer peer never breaks an older one.
package protocol

import (
	"encoding/json"
	"time"
)

// Version is the wire protocol version. Bump on any breaking change to the
// frames in this package; the agent reports it during handshake so the panel
// can flag stale agents (01 §4.9).
const Version = 1

// Frame types.
const (
	TypeHello      = "hello"       // agent → panel, first frame after dial
	TypeWelcome    = "welcome"     // panel → agent, handshake accepted
	TypeHeartbeat  = "heartbeat"   // agent → panel, every HeartbeatSec
	TypeSnapshot   = "snapshot"    // agent → panel, full host state
	TypeToolCall   = "tool.call"   // panel → agent
	TypeToolResult = "tool.result" // agent → panel

	// Privileged work runs on the agent, never in the panel: the panel has no
	// write access to /etc/systemd/system (M2-A2). A job is one run request,
	// zero or more progress frames, and one result.
	TypeJobRun      = "job.run"      // panel → agent
	TypeJobProgress = "job.progress" // agent → panel
	TypeJobResult   = "job.result"   // agent → panel
	TypeJobCancel   = "job.cancel"   // panel → agent
	TypeJobLog      = "job.log"      // agent → panel, one line at a time
)

// Frame is the envelope of every message on the link.
type Frame struct {
	Type           string          `json:"type"`
	ID             string          `json:"id,omitempty"`
	Hello          *Hello          `json:"hello,omitempty"`
	Welcome        *Welcome        `json:"welcome,omitempty"`
	Heartbeat      *Heartbeat      `json:"heartbeat,omitempty"`
	Snapshot       *Snapshot       `json:"snapshot,omitempty"`
	ToolCall       *ToolCall       `json:"tool_call,omitempty"`
	ToolResult     *ToolResult     `json:"tool_result,omitempty"`
	JobRun         *JobRun         `json:"job_run,omitempty"`
	JobProgress    *JobProgress    `json:"job_progress,omitempty"`
	JobResult      *JobResult      `json:"job_result,omitempty"`
	JobLog         *JobLog         `json:"job_log,omitempty"`
	JobCancel      *JobCancel      `json:"job_cancel,omitempty"`
	TerminalOpen   *TerminalOpen   `json:"terminal_open,omitempty"`
	TerminalOpened *TerminalOpened `json:"terminal_opened,omitempty"`
	TerminalInput  *TerminalInput  `json:"terminal_input,omitempty"`
	TerminalOutput *TerminalOutput `json:"terminal_output,omitempty"`
	TerminalResize *TerminalResize `json:"terminal_resize,omitempty"`
	TerminalClose  *TerminalClose  `json:"terminal_close,omitempty"`
	TerminalExit   *TerminalExit   `json:"terminal_exit,omitempty"`
	TerminalError  *TerminalError  `json:"terminal_error,omitempty"`
	Error          string          `json:"error,omitempty"`
	Raw            json.RawMessage `json:"-"`
}

// Hello is the first frame the agent sends. NodeID is stable across restarts
// (persisted next to the agent's data) so the panel keeps one row per machine.
type Hello struct {
	Protocol     int    `json:"protocol"`
	NodeID       string `json:"node_id"`
	Name         string `json:"name"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
	StartedAt    int64  `json:"started_at"` // unix seconds
	// Hostname is os.Hostname(). Name above stays the panel's label for the
	// node; this is the machine's own name, which a BFF needs before it can
	// call the HTTP API.
	Hostname string `json:"hostname,omitempty"`
	// APIAddr is the loopback base URL of the agent HTTP API ("http://ip:port"),
	// empty when the listener is disabled. Both fields are additive: an older
	// panel ignores unknown keys, so Version stays 1.
	APIAddr string `json:"api_addr,omitempty"`
}

// Welcome acknowledges the handshake and dictates the heartbeat cadence, so a
// deployment can slow agents down without shipping a new binary.
type Welcome struct {
	NodeID       string `json:"node_id"`
	ServerTime   int64  `json:"server_time"`
	HeartbeatSec int    `json:"heartbeat_sec"`
	// SampleSec is the metrics cadence the panel wants (05 §M0-5: 60s in the
	// tiny profile). Zero means "use the agent default", so an old panel and a
	// new agent still interoperate.
	SampleSec int `json:"sample_sec,omitempty"`
	// Tiny selects the low-memory profile on the agent. Additive: an old panel
	// omits it (false = standard), and an old agent ignores it.
	Tiny bool `json:"tiny,omitempty"`
	// Credential is the one-time nct_ secret minted when this handshake spent
	// an enr_ enrollment token. It is absent on every other handshake and on
	// reconnects; the agent persists it for the next dial.
	Credential string `json:"credential,omitempty"`
	// MirrorMode is the panel's GitHub download origin setting ("auto",
	// "direct" or "mirror"). Additive: an old panel omits it, which the agent
	// treats as auto, and an old agent ignores it.
	MirrorMode string `json:"mirror_mode,omitempty"`
}

// Heartbeat proves liveness. It is deliberately tiny: snapshots are separate
// so a missed metrics read never marks a live node offline.
type Heartbeat struct {
	Seq   uint64 `json:"seq"`
	AtSec int64  `json:"at"`
}

// ToolCall asks the agent to run one tool. Args is opaque JSON: the agent
// validates it against the tool it owns.
type ToolCall struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args,omitempty"`
}

// ToolResult is the answer to a ToolCall. Data is the tool's structured result;
// Code/Msg mirror the invoke error codes when OK is false.
type ToolResult struct {
	OK   bool            `json:"ok"`
	Data json.RawMessage `json:"data,omitempty"`
	Code string          `json:"code,omitempty"`
	Msg  string          `json:"msg,omitempty"`
}

// Snapshot is the full host state the agent pushes after a handshake, on every
// reconnect, and on demand. Everything in it comes from /proc (no fork).
type Snapshot struct {
	TakenAt   int64    `json:"taken_at"` // unix seconds
	Hostname  string   `json:"hostname"`
	UptimeSec int64    `json:"uptime_sec"`
	CPU       CPU      `json:"cpu"`
	Mem       Mem      `json:"mem"`
	Load      Load     `json:"load"`
	Disk      Disk     `json:"disk,omitempty"`
	Net       Net      `json:"net,omitempty"`
	Services  Services `json:"services"`
}

// Services is the systemd summary the home page card needs. Counting unit
// files is a readdir, not a fork: `systemctl list-units` would cost more than
// the whole snapshot.
type Services struct {
	// Enabled counts enabled .service units (the symlinks in
	// /etc/systemd/system and its *.wants directories).
	Enabled int `json:"enabled"`
	// Systemd is false in containers and on non-systemd distros, so the UI can
	// say "not detected" instead of showing a misleading 0.
	Systemd bool `json:"systemd"`
}

// CPU is the processor summary from /proc/cpuinfo + /proc/stat.
type CPU struct {
	Model    string  `json:"model"`
	Cores    int     `json:"cores"`
	MHz      float64 `json:"mhz,omitempty"`
	UsagePct float64 `json:"usage_pct"` // busy share since the previous sample
	// WarmingUp is true only when no CPU percentage has ever been measured.
	// Clients must render "—", not 0%. A collector that has a previous valid
	// value reports it with Estimated instead.
	WarmingUp bool `json:"warming_up,omitempty"`
	// Estimated is true when UsagePct is useful but not a full-window reading:
	// it came from the short startup prime, or was carried over because the
	// current delta is shorter than the 5s sampling window. Clients should
	// render the value (not "waiting"), optionally marking it as the last
	// sample; it must not be presented as a freshly measured current value.
	Estimated bool `json:"estimated,omitempty"`
}

// Mem is /proc/meminfo, in kibibytes.
type Mem struct {
	TotalKB     uint64  `json:"total_kb"`
	AvailableKB uint64  `json:"available_kb"`
	UsedKB      uint64  `json:"used_kb"`
	UsedPct     float64 `json:"used_pct"`
}

// Load is /proc/loadavg.
type Load struct {
	One     float64 `json:"one"`
	Five    float64 `json:"five"`
	Fifteen float64 `json:"fifteen"`
	Procs   int     `json:"procs"` // runnable entities
}

// Disk is the root filesystem fill level, taken with statfs (no fork, no df).
type Disk struct {
	TotalKB uint64  `json:"total_kb"`
	UsedKB  uint64  `json:"used_kb"`
	UsedPct float64 `json:"used_pct"`
	// IO is per physical device, not a mount point: the dashboard lets the
	// operator pick several disks and shows throughput rather than fill level.
	IO []DiskIO `json:"io,omitempty"`
}

// DiskIO is one block device's delta since the previous collector sample.
type DiskIO struct {
	Name      string  `json:"name"`
	ReadBps   float64 `json:"read_bps"`
	WriteBps  float64 `json:"write_bps"`
	ReadIOPS  float64 `json:"read_iops"`
	WriteIOPS float64 `json:"write_iops"`
	AwaitMs   float64 `json:"await_ms,omitempty"`
}

// Net is the aggregate non-loopback interface traffic from /proc/net/dev.
// RXBytes/TXBytes are cumulative counters; the Bps fields are a delta against
// the previous collector sample and are zero while warming up.
type Net struct {
	RXBytes uint64  `json:"rx_bytes"`
	TXBytes uint64  `json:"tx_bytes"`
	RXBps   float64 `json:"rx_bps,omitempty"`
	TXBps   float64 `json:"tx_bps,omitempty"`
	// Interfaces keeps the per-NIC counters; the aggregate fields above stay
	// for older clients and for the host card.
	Interfaces []NetInterface `json:"interfaces,omitempty"`
}

// NetInterface is one non-loopback NIC's delta since the previous sample.
type NetInterface struct {
	Name    string  `json:"name"`
	RXBytes uint64  `json:"rx_bytes"`
	TXBytes uint64  `json:"tx_bytes"`
	RXBps   float64 `json:"rx_bps"`
	TXBps   float64 `json:"tx_bps"`
}

// JobRun asks the agent to perform one privileged job. An app job carries only
// the app id: the agent reads the manifest from its own root-owned directory
// and generates the unit from its own template, so a compromised panel cannot
// ask the agent to install something else or to write a unit it invented. Other
// kinds (cron_run, backup) carry their argv/paths, which the panel already
// validated; none of them is a shell line.
type JobRun struct {
	ID   string `json:"id"`            // job id, echoed on every frame
	Kind string `json:"kind"`          // app_install | app_uninstall | app_start | app_stop | cron_run | backup
	App  string `json:"app,omitempty"` // app id; must exist in the local manifests
	// NodeID is the target selected at submission time. It is carried on the
	// frame for auditing; routing is done by the panel's hub/session.
	NodeID string `json:"node_id,omitempty"`
	// M2-C: every job runs in a scope on the node, so the panel has to send what
	// the child needs instead of keeping it in a local process.
	Target  string   `json:"target,omitempty"`  // cron task id / backup source / scan root
	Dest    string   `json:"dest,omitempty"`    // backup destination
	Command []string `json:"command,omitempty"` // cron_run argv, never a shell line
	// RunAs is the user the scope runs as: "saopanel" (default) or "root". Empty
	// keeps the agent's own identity, which is what app work and backups use.
	RunAs         string `json:"run_as,omitempty"`
	RuntimeMaxSec int    `json:"runtime_max_sec,omitempty"` // the task's own timeout; 0 = the scope's 2h
	ProbeSec      int    `json:"probe_sec,omitempty"`
	// Backup is set only by the site backup/restore/clone kinds. It carries
	// the exact paths and configuration bytes the panel already validated;
	// the agent still re-checks every path against its own roots.
	Backup *BackupRun `json:"backup,omitempty"`
	// Database is set only by database dump/import kinds. It carries paths and
	// connection metadata, never a password; Secret is a 0600 file.
	Database *DatabaseRun `json:"database,omitempty"`
	// Cron is set only by a cron_run whose task type is not shell. A shell task
	// keeps using Command (an argv, never a shell line).
	Cron *CronTask `json:"cron,omitempty"`
	// KeepData is an app uninstall's data choice. DeleteData records that the
	// choice was explicit and false; without it a zero KeepData means "the body
	// said nothing" and the child preserves the data tree.
	KeepData   bool `json:"keep_data"`
	DeleteData bool `json:"delete_data,omitempty"`
}

// BackupRun is the wire shape of one backup job. Conf and SiteJSON are data,
// not paths: the panel captured them before the job started, so a site change
// during the copy cannot make the manifest disagree with the archive.
type BackupRun struct {
	ID       string `json:"id"`
	SiteID   string `json:"site_id"`
	SiteJSON string `json:"site_json,omitempty"`
	Conf     string `json:"conf,omitempty"`
	Root     string `json:"root,omitempty"`
	Archive  string `json:"archive,omitempty"`
	Staging  string `json:"staging,omitempty"`
	// Databases are already-finished logical dumps the archive child must
	// include. The panel staged them before submitting this job; the child
	// verifies each digest while writing the tar entry.
	Databases []BackupDatabase `json:"databases,omitempty"`
	Actor     string           `json:"actor,omitempty"`
	Tool      string           `json:"tool,omitempty"`
}

// BackupDatabase is one dump carried by a site backup job. SourcePath and
// BackupName stay inside the panel/agent channel and are never returned by an
// HTTP API.
type BackupDatabase struct {
	ServerID   string    `json:"server_id"`
	Database   string    `json:"database"`
	Engine     string    `json:"engine"`
	Tool       string    `json:"tool,omitempty"`
	Charset    string    `json:"charset,omitempty"`
	SourcePath string    `json:"source_path"`
	BackupName string    `json:"backup_name,omitempty"`
	SizeBytes  int64     `json:"size_bytes"`
	SHA256     string    `json:"sha256"`
	CreatedAt  time.Time `json:"created_at"`
}

// JobProgress is one progress report. It is advisory: the agent's result is the
// only thing the panel treats as final.
type JobProgress struct {
	ID      string `json:"id"`
	Percent int    `json:"percent"`
	Message string `json:"message,omitempty"`
}

// JobLog is one line of a job's log. Seq is assigned by the writer that owns the
// log, so lines keep their order across reconnects; the panel renumbers only if
// it has to.
type JobLog struct {
	ID     string `json:"id"`
	Seq    int64  `json:"seq,omitempty"`
	Level  string `json:"level,omitempty"`  // debug | info | warn | error
	Stream string `json:"stream,omitempty"` // stdout | stderr | install
	Line   string `json:"line"`
}

// JobResult ends a run. Code mirrors the installer's error codes.
type JobResult struct {
	ID   string `json:"id"`
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	// ExitCode is the job process's status when it had one; nil means "no
	// process or not reported". The UI shows it next to a failed run.
	ExitCode *int `json:"exit_code,omitempty"`
}

// JobCancel asks the agent to stop a run. The agent kills the unpack and clears
// the directory before it answers, so a cancelled install leaves nothing.
type JobCancel struct {
	ID string `json:"id"`
}

// Codes that cross the link and end up in a job row. They are declared here so
// both halves can name them without importing each other.
const (
	// CodeNodeOffline is "the agent link went away": distinct from "no agent was
	// ever there", and from a user pressing cancel.
	CodeNodeOffline = "node_offline"
	// CodeExecutorUnavailable is "this deployment cannot run this job here".
	CodeExecutorUnavailable = "executor_unavailable"
)
