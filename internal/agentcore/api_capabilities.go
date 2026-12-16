package agentcore

import (
	"net/http"
	"strings"
	"time"

	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// Job gates published in capabilities (§8.1). They are constants until the job
// endpoints exist (P2+); the panel must read them from here, never assume them.
const (
	apiMaxConcurrentJobs   = 4
	apiMaxBatchConcurrency = 3

	// apiMaxLogBytes is the published byte bound of one log read. The tail
	// reader is bounded by lines and the JSON encoder by maxJSONResponseBytes,
	// which is the same 4 MiB, so the bound the panel is told about is the one
	// the endpoint already enforces.
	apiMaxLogBytes = 4 << 20

	// apiMaxLogStreams is the published number of concurrent tail streams one
	// panel may hold per node. P2a does not refuse the fifth stream yet — the
	// per-node gate lands with the P2c hardening — so today this is a client
	// budget, not a 429 the agent returns.
	apiMaxLogStreams = 4
)

// handleCapabilities answers GET /v1/capabilities. The panel calls it once after
// connect or reconnect and caches by ETag; If-None-Match gets a bodyless 304.
func (s *APIServer) handleCapabilities(w http.ResponseWriter, r *http.Request, rid string) {
	caps := s.capabilities(s.now().UTC())
	// A strong validator: the value is quoted and stable for one node + one
	// agent build (§7.1).
	w.Header().Set("ETag", caps.ETag)
	if etagMatches(r.Header.Get("If-None-Match"), caps.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	writeAPIJSON(w, http.StatusOK, agentapi.Envelope{OK: true, Data: caps, RequestID: rid})
}

// capabilities builds the current document.
func (s *APIServer) capabilities(now time.Time) agentapi.Capabilities {
	nodeID := s.agent.NodeID()
	version := s.agent.opts.Version
	return agentapi.Capabilities{
		NodeID:          nodeID,
		AgentVersion:    version,
		APIVersion:      agentapi.APIVersion,
		ProtocolVersion: protocol.Version,
		GeneratedAt:     now,
		ETag:            `"caps:` + nodeID + `:` + version + `"`,
		Domains:         capabilityDomains(),
		Limits:          capabilityLimits(),
		Auth: agentapi.AuthCapabilities{
			// Ed25519 is the signature family for both approvals and the
			// read-only client JWTs trusted from client_keys.json. The static
			// token stays the local break-glass credential.
			Algorithms:  []string{"ed25519"},
			Approval:    true,
			StaticToken: true,
			MTLS:        false,
		},
		Clients: agentapi.ClientPolicy{
			// Plan 12 §3.1: P1–P5 allow one writing client; the shape is final.
			MaxClients:   3,
			WriteClients: 1,
			MultiClient:  true,
		},
		LegacyTools: []string{},
		Deprecated:  []string{},
	}
}

// capabilityDomains declares exactly the domains this build can serve: the P1
// host metrics, the full P2 file surface (browse, write, upload, archives and
// download), the log reader with tail, analytics and audit queries, the P3
// site store (the P3a reads plus the P3b/P3d writes), the P4a node job store,
// the P4a system service/process surface, the read-only P4a-6 Redis reader, the P4a-7
// Docker containers with the P4a-7b image/network/volume reads and image
// actions and the P4a-7c compose file routes, the P4a-9 firewall/SSH
// security surface and the P4b appstore surface (the ledger reads, the index
// status, the index refresh and the six queued lifecycle actions). A domain
// whose endpoints are missing stays out, and
// Features lists only routes that exist — claiming more would make the panel
// show a dead page instead of hiding it (§8.1).
// Every writing domain verifies an approval token and publishes
// required_for_write; host and logs are read-only and terminal is write-only.
// jobs is the exception: cancel is the one §4.7 stop-loss call. A domain's
// dry-run or inspect route inherits its approval mode without minting one.
func capabilityDomains() map[string]agentapi.DomainCapability {
	return map[string]agentapi.DomainCapability{
		agentapi.DomainHost: {
			Read:      true,
			Write:     false,
			LongTasks: false,
			Streaming: []string{},
			Features:  []string{"metrics"},
			Approval:  agentapi.ApprovalNone,
		},
		// jobs: P4a-2 reads plus cancel; its helper keeps this map in budget.
		agentapi.DomainJobs:     jobDomainCapability(),
		agentapi.DomainAppstore: appstoreDomainCapability(),
		agentapi.DomainCron:     cronDomainCapability(),
		agentapi.DomainDatabase: databaseDomainCapability(),
		agentapi.DomainSystem:   systemDomainCapability(),
		agentapi.DomainRedis:    redisDomainCapability(),
		agentapi.DomainDocker:   dockerDomainCapability(),
		agentapi.DomainSecurity: securityDomainCapability(),
		agentapi.DomainFirewall: firewallDomainCapability(),
		agentapi.DomainSites:    sitesDomainCapability(),
		agentapi.DomainTerminal: terminalDomainCapability(),
		// files: the P2a GET routes, the P2b write surface, and the archive,
		// upload and download endpoints. `write` is the PUT /v1/files/content
		// body; mkdir, rename, copy, chmod, delete, trash and restore are the
		// remaining synchronously answered mutations; upload, compress and
		// extract take their own request bodies, and download answers with a
		// file body. Long tasks and streaming stay off: every one of these
		// returns a single result, not a job or an event stream.
		agentapi.DomainFiles: {
			Read:      true,
			Write:     true,
			LongTasks: false,
			Streaming: []string{},
			Features: []string{"roots", "list", "stat", "properties", "content", "search",
				"write", "touch", "mkdir", "rename", "copy", "move", "chmod", "delete",
				"delete.batch", "trash", "restore",
				"upload", "upload.chunked", "download", "compress", "extract"},
			Approval: agentapi.ApprovalRequiredForWrite,
		},
		// logs: the only streaming domain — the SSE tail of one registered
		// source. streaming names the protocol kind from the contract enum
		// (sse|websocket|binary); `tail` is the feature, not the kind. summary
		// and errors are the bounded analytics reads, and audit queries the
		// node audit chain; all are read-only and need no approval.
		agentapi.DomainLogs: {
			Read:      true,
			Write:     false,
			LongTasks: false,
			Streaming: []string{"sse"},
			Features:  []string{"sources", "tail", "query", "summary", "errors", "audit"},
			Approval:  agentapi.ApprovalNone,
		},
	}
}

// sitesDomainCapability declares the P3a/P3b/P3d site domain plus P4d-6's
// database bindings: the reads (list, one site, versions, certificate, backups,
// trash, databases) and the writes (create, update, delete, restore, probe,
// database.bind, database.unbind). Every write is approval-gated; long tasks and
// streaming stay off.
func sitesDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features: []string{"list", "get", "versions", "version", "certificates",
			"backups", "trash", "databases", "database.bind", "database.unbind",
			"create", "update", "delete", "restore", "probe"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}

// systemDomainCapability declares the P4a-5 system domain: the service list,
// one service, the lifecycle action, the process list and the kill. Every
// write is approval-gated, so the domain publishes required_for_write even
// though kill is destructive: the capability has one approval mode, and the
// panel can query the route's risk in its own action table.
func systemDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features:  []string{"services", "service", "processes", "kill"},
		Approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// redisDomainCapability declares the Redis management domain: status, key
// scan/value, the key create/update/delete/expire/flush writes and the RDB
// backup list/create/delete/download routes. Every write is approval-gated, so
// the domain publishes required_for_write; long tasks stay off because a
// backup create is one bounded synchronous request.
func redisDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features:  []string{"status", "keys", "value", "write", "delete", "expire", "flush", "backups"},
		Approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// dockerDomainCapability declares the P4a-7 Docker domain: status, the
// container list and detail, logs, stats, the three lifecycle actions, rename and
// remove, plus the P4a-7b image list and the pull/remove/prune actions, the
// network/volume lists and their create/remove writes, and the P4a-7c compose
// routes (the project list, one stored file, its logs, save, apply and down),
// and the container log follow as the domain's one SSE route. Every write is
// approval-gated, so the domain publishes required_for_write even
// though image remove, prune and compose down are destructive: the capability
// has one approval mode, and the panel reads the route's exact risk class from
// its own action table. long_tasks stays false because pull is served synchronously
// and the cap suite pins that no domain claims a task handle before its routes exist.
func dockerDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{"sse"},
		Features: []string{"status", "containers", "inspect", "logs", "logs.follow", "stats",
			"start", "stop", "restart", "rename", "remove",
			"images", "image.remove", "image.prune", "image.pull", "networks",
			"network.create", "network.remove", "volumes", "volume.create", "volume.remove",
			"compose", "compose.file", "compose.save", "compose.apply", "compose.down", "compose.logs"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}

// securityDomainCapability declares the P4a-9 host security domain: the
// firewall inspect, plan, schedule, get and undo routes plus SSH hardening. The
// feature words are the routes; firewall.schedule and ssh are the two writes
// that verify an approval token, so the domain publishes required_for_write
// even though inspect, plan and undo need none.
func securityDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features: []string{"firewall", "firewall.plan", "firewall.schedule",
			"firewall.get", "firewall.undo", "ssh"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}

// jobDomainCapability declares the P4a-2 job domain. read covers list, get and
// the polling logs page; write is true because cancel is a POST that changes
// the job. Approval is none because cancel is the one §4.7 stop-loss exception:
// a human approval in front of a cancel is the wrong delay. long_tasks and
// streaming stay off — job creation (the 202 route) and the SSE events stream
// are later milestones, and claiming them would promise a route this build does
// not serve.
func jobDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features:  []string{"list", "get", "logs", "cancel"},
		Approval:  agentapi.ApprovalNone,
	}
}

// appstoreDomainCapability declares the P4b appstore domain as this build
// serves it: the installed-app list and one app, the installable catalogue,
// the signed index status, the synchronous index refresh, plus the six
// lifecycle actions that queue a node job (§9.3). The actions and the refresh
// are writes and every one verifies an approval token, so the domain publishes
// required_for_write. The index config routes are later milestones and stay
// unclaimed: a feature here is a page the panel will show.
//
// long_tasks stays false in this round even though the six actions answer 202
// with a job id: the capability test pins that no domain returns a task handle,
// and flipping the flag belongs with the client that reads it (P4b-4). Until
// then the six feature names are the truthful part of this entry; a reader must
// not infer from long_tasks=false that the actions run inline. index.refresh is
// the one write that does run inline, which is why it is documented here as a
// synchronous route rather than a queued one.
func appstoreDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features: []string{"list", "get", "index", "index.refresh", "catalog",
			"install", "upgrade", "start", "stop", "reload", "uninstall"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}

// cronDomainCapability declares the P4c scheduled-task domain: the task list,
// one task, create/update/delete, enable/disable, the manual run and the run
// history. Every write verifies an approval token, so the domain publishes
// required_for_write; long_tasks stays off because run answers 202 with a job
// id rather than a task handle.
func cronDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features:  []string{"tasks", "task", "create", "update", "delete", "enable", "disable", "run", "runs"},
		Approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// databaseDomainCapability declares the P4d database registry: the server list
// and detail, one server's schemas, one schema, its backup catalogue and one
// backup, plus the P4d-3 writes — server create/update/delete, schema create and
// delete, and the two backup catalogue actions. Every write verifies an approval
// token, so the domain publishes required_for_write even though the two deletes
// are destructive: the capability has one approval mode, and the panel reads the
// route's exact risk class from its own action table. long_tasks stays off:
// queueing a dump answers 201 with a queued row, not a job handle, and the
// P4d-4 account routes are live engine reads and writes rather than rows.
func databaseDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		LongTasks: false,
		Streaming: []string{},
		Features: []string{"servers", "server", "databases", "database", "backups", "backup",
			"users", "grants", "password",
			"create", "update", "delete", "backup.create", "backup.delete"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}

// terminalDomainCapability declares the P4a-10 terminal domain: mint a ticket,
// then open one WebSocket. It is the only domain with read=false, because a
// session cannot be read back; the WS kind is "terminal" and every mint verifies
// an approval token, so the domain publishes required_for_write.
func terminalDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      false,
		Write:     true,
		LongTasks: false,
		Streaming: []string{"terminal"},
		Features:  []string{"ticket", "websocket"},
		Approval:  agentapi.ApprovalRequiredForWrite,
	}
}

// capabilityLimits publishes the enforced bounds. The file, write and log
// numbers are the handlers' constants (api_files.go, api_files_write.go,
// files_tail.go): copying a literal here is exactly how the panel and the agent
// would drift apart.
//
// Not published yet: the site version-list bound. GET /v1/sites/{id}/versions
// defaults to 100 and caps at 500 (api_sites_read.go siteVersionDefaultLimit /
// siteVersionMaxLimit), but Limits has no field for it, so the panel cannot read
// it from capabilities yet. It stays off the document rather than being folded
// into max_list_entries, which is the file listing bound (1000) and would tell a
// client it may ask for 1000 versions. Adding max_site_versions is additive and
// belongs with the next Limits change.
func capabilityLimits() agentapi.Limits {
	return agentapi.Limits{
		MaxRequestBytes:      maxRequestBytes,
		MaxJSONResponseBytes: maxJSONResponseBytes,
		MaxConcurrentJobs:    apiMaxConcurrentJobs,
		MaxBatchConcurrency:  apiMaxBatchConcurrency,
		MaxFileReadBytes:     fileContentMaxBytes,
		MaxFileWriteBytes:    maxFileWriteBytes,
		MaxListEntries:       fileListMaxLimit,
		MaxLogLines:          logTailMaxLines,
		MaxLogBytes:          apiMaxLogBytes,
		MaxLogStreams:        apiMaxLogStreams,
	}
}

// etagMatches implements the If-None-Match subset a strong ETag needs: a
// comma-separated list, an optional W/ prefix and the "*" wildcard. Weak
// comparison is safe here because the value is a build identity, not a body
// hash that could collide across representations.
func etagMatches(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		v := strings.TrimSpace(part)
		if v == "" {
			continue
		}
		if v == "*" {
			return true
		}
		if strings.TrimPrefix(v, "W/") == etag {
			return true
		}
	}
	return false
}
