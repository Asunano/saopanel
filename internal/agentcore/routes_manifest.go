package agentcore

import "net/http"

// AuthMode is how a route authenticates. Every route but the terminal socket
// needs the bearer token (static or client JWT); the socket spends a one-time
// ticket because a browser WebSocket cannot set a header.
type AuthMode string

const (
	AuthBearer AuthMode = "bearer"
	AuthTicket AuthMode = "ticket"
)

// MediaKind is the success body shape, which decides the generated OpenAPI
// response: a JSON envelope, a file, an SSE stream or a WebSocket upgrade.
type MediaKind string

const (
	MediaJSON   MediaKind = "json"
	MediaBinary MediaKind = "binary"
	MediaSSE    MediaKind = "sse"
	MediaWS     MediaKind = "websocket"
)

// Exemption reasons for a write that carries no approval token.
const (
	// ExemptStopLoss is §4.7: stopping work reduces risk, so demanding a human
	// decision first would be the wrong delay (job cancel, firewall undo).
	ExemptStopLoss = "stop-loss"
	// ExemptDryRun is a POST that computes an answer and writes nothing
	// (firewall plan, nginx adopt with dry_run, site preview).
	ExemptDryRun = "dry-run"
	// ExemptReadShaped is a POST with read semantics: the answer depends on the
	// live host, so GET would invite caching (site probe).
	ExemptReadShaped = "read-semantics"
	// ExemptUploadSession is a chunk/complete call of a chunked upload. Its
	// approval was spent at init (files.upload / docker.image.upload), which
	// bound the target path and metadata; the session id created there
	// authorises the later calls, so
	// re-minting a token per 8 MiB chunk would add latency and no decision.
	ExemptUploadSession = "upload-session"
)

// Route is one endpoint: method, path template, owning domain and the policy
// the dispatcher enforces. Approval is comma-separated when the action word
// selects the tool (POST /v1/apps/{id}/{action}).
type Route struct {
	Method   string
	Pattern  string
	Domain   string
	Auth     AuthMode
	Write    bool
	Approval string
	Exempt   string
	Scope    string
	Media    MediaKind
	Summary  string
}

// readRoute declares a bearer-authenticated read.
func readRoute(pattern, domain, summary string) Route {
	return Route{Method: http.MethodGet, Pattern: pattern, Domain: domain, Auth: AuthBearer,
		Scope: domain + ":read", Media: MediaJSON, Summary: summary}
}

// readRouteAs is readRoute with a non-JSON success body.
func readRouteAs(media MediaKind, pattern, domain, summary string) Route {
	r := readRoute(pattern, domain, summary)
	r.Media = media
	return r
}

// writeRoute declares a write that spends a panel approval token.
func writeRoute(method, pattern, domain, approval, summary string) Route {
	return Route{Method: method, Pattern: pattern, Domain: domain, Auth: AuthBearer,
		Write: true, Approval: approval, Scope: domain + ":write", Media: MediaJSON, Summary: summary}
}

// exemptRoute declares a write the contract deliberately lets through without
// a token; reason is one of the Exempt* constants.
func exemptRoute(method, pattern, domain, reason, summary string) Route {
	return Route{Method: method, Pattern: pattern, Domain: domain, Auth: AuthBearer,
		Write: true, Exempt: reason, Scope: domain + ":write", Media: MediaJSON, Summary: summary}
}

// ticketRoute declares the terminal socket: no bearer, a one-time ticket.
func ticketRoute(pattern, domain, summary string) Route {
	return Route{Method: http.MethodGet, Pattern: pattern, Domain: domain, Auth: AuthTicket,
		Scope: domain + ":read", Media: MediaWS, Summary: summary}
}

// agentRoutes is the single source of truth. Order is the OpenAPI order: it
// groups the surface by domain and never depends on map iteration.
var agentRoutes = []Route{
	// system: health, capabilities, inventory, services, processes.
	readRoute(apiPathHealth, "system", "Liveness and readiness"),
	readRoute(apiPathCapabilities, "system", "Advertised capabilities and limits"),
	readRoute(apiPathInventory, "system", "Node inventory snapshot"),
	readRoute(apiPathServices, "system", "List host services"),
	readRoute(apiPathServices+"/{unit}", "system", "Read one host service"),
	writeRoute(http.MethodPost, apiPathServices+"/{unit}/{action}", "system", "system.service", "Start, stop or restart one service"),
	readRoute(apiPathProcesses, "system", "List host processes"),
	writeRoute(http.MethodDelete, apiPathProcesses+"/{pid}", "system", "system.process.kill", "Kill one process"),

	// sites: the collection, trash, and the {id} children.
	readRoute(apiPathSites, "sites", "List sites"),
	writeRoute(http.MethodPost, apiPathSites, "sites", "sites.create", "Create a site"),
	exemptRoute(http.MethodPost, apiPathSites+"/preview", "sites", ExemptDryRun, "Render a site configuration without writing it"),
	readRoute(apiPathSitesTrash, "sites", "List archived sites"),
	writeRoute(http.MethodDelete, apiPathSitesTrash+"/{trash_id}", "sites", "sites.delete", "Purge one archived site"),
	writeRoute(http.MethodPost, apiPathSitesTrash+"/{trash_id}/restore", "sites", "sites.restore", "Restore an archived site"),
	readRoute(apiPathSites+"/{id}", "sites", "Read one site"),
	writeRoute(http.MethodPut, apiPathSites+"/{id}", "sites", "sites.update", "Replace a site"),
	writeRoute(http.MethodDelete, apiPathSites+"/{id}", "sites", "sites.delete", "Archive a site to trash"),
	readRoute(apiPathSites+"/{id}/versions", "sites", "List site configuration versions"),
	readRoute(apiPathSites+"/{id}/versions/{version}", "sites", "Read one site version"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/versions/{version}/restore", "sites", "sites.restore", "Restore a site version"),
	readRoute(apiPathSites+"/{id}/certificates", "sites", "Read the site certificate"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/certificates", "sites", "sites.certificate.issue", "Issue or renew a certificate"),
	writeRoute(http.MethodDelete, apiPathSites+"/{id}/certificates", "sites", "sites.certificate", "Remove certificate metadata"),
	writeRoute(http.MethodPut, apiPathSites+"/{id}/certificates/settings", "sites", "sites.update", "Set force_https and HSTS"),
	readRoute(apiPathSites+"/{id}/backups", "sites", "List site backups"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/backups", "sites", "sites.backup", "Create a site backup"),
	readRoute(apiPathSites+"/{id}/backups/{backup_id}", "sites", "Read one site backup"),
	writeRoute(http.MethodDelete, apiPathSites+"/{id}/backups/{backup_id}", "sites", "sites.backup.delete", "Retire a site backup"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/backups/{backup_id}/restore", "sites", "sites.backup.restore", "Restore a site backup"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/backups/{backup_id}/clone", "sites", "sites.backup.clone", "Clone a site from a backup"),
	readRoute(apiPathSites+"/{id}/databases", "sites", "List database bindings of a site"),
	writeRoute(http.MethodPost, apiPathSites+"/{id}/databases", "sites", "sites.database", "Bind a database to a site"),
	writeRoute(http.MethodDelete, apiPathSites+"/{id}/databases/{database_id}", "sites", "sites.database.delete", "Unbind a database from a site"),
	exemptRoute(http.MethodPost, apiPathSites+"/{id}/probe", "sites", ExemptReadShaped, "Probe a site over loopback"),

	// apps: ledger, catalogue, signed index, lifecycle.
	readRoute(apiPathApps, "apps", "List installed applications"),
	readRoute(apiPathAppsCatalog, "apps", "List installable applications"),
	readRoute(apiPathAppsIndex, "apps", "Read the signed application index status"),
	writeRoute(http.MethodPost, apiPathAppsIndexRefresh, "apps", "appstore.index", "Refresh the signed application index"),
	readRoute(apiPathApps+"/{id}", "apps", "Read one installed application"),
	writeRoute(http.MethodPost, apiPathApps+"/{id}/{action}", "apps", "apps.install,apps.lifecycle", "Run one application lifecycle action"),

	// jobs: the node job store and its stop-loss cancel.
	readRoute(apiPathJobs, "jobs", "List node jobs"),
	readRoute(apiPathJobs+"/{id}", "jobs", "Read one node job"),
	readRoute(apiPathJobs+"/{id}/logs", "jobs", "Read the log lines of a node job"),
	exemptRoute(http.MethodPost, apiPathJobs+"/{id}/cancel", "jobs", ExemptStopLoss, "Cancel a node job"),

	// files: browser, content, transfer and trash.
	readRoute(apiPathFiles, "files", "List a directory"),
	writeRoute(http.MethodDelete, apiPathFiles, "files", "files.delete", "Delete files or directories"),
	readRoute(apiPathFilesContent, "files", "Read one file"),
	writeRoute(http.MethodPut, apiPathFilesContent, "files", "files.write", "Write one file"),
	readRoute(apiPathFilesRoots, "files", "List the allowed file roots"),
	readRoute(apiPathFilesStat, "files", "Stat one path"),
	readRoute(apiPathFilesSearch, "files", "Search under a root"),
	readRoute(apiPathFilesProperties, "files", "Read one path's properties"),
	readRouteAs(MediaBinary, apiPathFilesDownload, "files", "Download one file"),
	writeRoute(http.MethodPost, apiPathFilesDirectories, "files", "files.mkdir", "Create a directory"),
	writeRoute(http.MethodPost, apiPathFilesRename, "files", "files.rename", "Rename a path or a batch"),
	writeRoute(http.MethodPost, apiPathFilesCopy, "files", "files.copy", "Copy a path or a selection"),
	writeRoute(http.MethodPost, apiPathFilesMove, "files", "files.move", "Move a path or a selection"),
	writeRoute(http.MethodPost, apiPathFilesTouch, "files", "files.touch", "Create an empty file"),
	writeRoute(http.MethodPost, apiPathFilesDeleteBatch, "files", "files.delete.batch", "Delete a selection"),
	writeRoute(http.MethodPost, apiPathFilesChmod, "files", "files.chmod", "Change permissions"),
	writeRoute(http.MethodPost, apiPathFilesChown, "files", "files.chown", "Change owner"),
	writeRoute(http.MethodPut, apiPathClientKeys, "admin", "clients.write", "Replace the client key trust copy"),
	writeRoute(http.MethodPut, apiPathLogsLifecycle, "logs", "logs.lifecycle.write", "Replace log lifecycle policy"),
	writeRoute(http.MethodPost, apiPathLogsLifecycleRun, "logs", "logs.lifecycle.run", "Run log rotation now"),
	writeRoute(http.MethodPost, apiPathPanelBackupRun, "logs", "logs.panel_backup.run", "Run a panel backup now"),
	writeRoute(http.MethodPost, apiPathFilesUpload, "files", "files.upload", "Upload a file"),
	writeRoute(http.MethodPost, apiPathFilesUploads, "files", "files.upload", "Start a chunked upload"),
	exemptRoute(http.MethodPut, apiPathFilesUploads+"/{upload_id}/chunks/{index}", "files",
		ExemptUploadSession, "Send one chunk of a chunked upload"),
	exemptRoute(http.MethodPost, apiPathFilesUploads+"/{upload_id}/complete", "files",
		ExemptUploadSession, "Commit a chunked upload"),
	exemptRoute(http.MethodDelete, apiPathFilesUploads+"/{upload_id}", "files",
		ExemptStopLoss, "Cancel a chunked upload"),
	writeRoute(http.MethodPost, apiPathFilesCompress, "files", "files.compress", "Compress paths into an archive"),
	writeRoute(http.MethodPost, apiPathFilesExtract, "files", "files.extract", "Extract an archive"),
	readRoute(apiPathFilesTrash, "files", "List the file trash"),
	writeRoute(http.MethodPost, apiPathFilesTrashRestore, "files", "files.trash.restore", "Restore a trashed path"),
	writeRoute(http.MethodPost, apiPathFilesTrashPurge, "files", "files.trash.purge", "Purge the file trash"),

	// ai: chat attachments stored on the node (P9-6, plan §3.7.5). Init binds the
	// directory and the chunked session; delete removes the directory. The bytes
	// travel through the files upload routes above, so this domain has no chunk
	// route of its own and the panel never buffers an attachment.
	writeRoute(http.MethodPost, apiPathAIAttachments, "ai", "ai.attachment.upload", "Create one attachment directory and its chunked upload"),
	writeRoute(http.MethodDelete, apiPathAIAttachments+"/{session_id}/{attachment_id}", "ai", "ai.attachment.delete", "Remove one attachment directory"),

	// logs: sources, tail, stream, analytics, audit.
	readRoute(apiPathLogsSources, "logs", "List log sources"),
	readRoute(apiPathClientKeys, "admin", "Read the client key trust copy"),
	readRoute(apiPathLogsLifecycle, "logs", "Read log lifecycle status"),
	readRoute(apiPathPanelBackups, "logs", "Read panel backup status"),
	readRouteAs(MediaBinary, apiPathPanelBackupDown, "logs", "Download one panel backup"),
	readRoute(apiPathLogsTail, "logs", "Read the tail of one log source"),
	readRouteAs(MediaSSE, apiPathLogsTailStream, "logs", "Stream the tail of one log source (SSE)"),
	readRoute(apiPathLogsQuery, "logs", "Query one log source"),
	readRoute(apiPathLogsSummary, "logs", "Summarise one log source"),
	readRoute(apiPathLogsErrors, "logs", "Group the errors of one log source"),
	readRoute(apiPathLogsAudit, "logs", "Read the agent audit chain"),

	// terminal: the ticket mint and the socket that spends it.
	writeRoute(http.MethodPost, apiPathTerminalTickets, "terminal", "terminal.open", "Mint a one-time terminal ticket"),
	ticketRoute(apiPathTerminalWS, "terminal", "Terminal WebSocket (ticket in ?ticket=)"),

	// docker: engine status, containers, images, storage, compose.
	readRoute(apiPathDockerStatus, "docker", "Read Docker engine status"),
	readRoute(apiPathDockerStatsBatch, "docker", "Sample the stats of up to 64 containers"),
	readRoute(apiPathDockerHost, "docker", "Read the Docker host installer status"),
	writeRoute(http.MethodPost, apiPathDockerHostInstall, "docker", "docker.host.install", "Install Docker on the host"),
	writeRoute(http.MethodPut, apiPathDockerHostMirror, "docker", "docker.host.mirror", "Write the Docker registry mirror configuration"),
	writeRoute(http.MethodPost, apiPathDockerHostUninstall, "docker", "docker.host.uninstall", "Uninstall Docker Engine from the host"),
	writeRoute(http.MethodPost, apiPathDockerHostService, "docker", "docker.host.service", "Start, stop or restart the Docker service"),
	readRoute(apiPathContainers, "docker", "List containers"),
	writeRoute(http.MethodPost, apiPathContainers, "docker", "docker.container", "Create a container"),
	writeRoute(http.MethodPost, apiPathContainersPrune, "docker", "docker.container.prune", "Prune stopped containers"),
	readRoute(apiPathContainers+"/{id}", "docker", "Inspect one container"),
	writeRoute(http.MethodDelete, apiPathContainers+"/{id}", "docker", "docker.container.remove", "Remove one container"),
	readRoute(apiPathContainers+"/{id}/logs", "docker", "Read the logs of one container"),
	readRouteAs(MediaSSE, apiPathContainersLogsStream, "docker", "Follow the logs of one container (SSE)"),
	readRoute(apiPathContainers+"/{id}/stats", "docker", "Read the stats of one container"),
	writeRoute(http.MethodPost, apiPathContainers+"/{id}/{action}", "docker", "docker.container", "Start, stop, restart or rename a container"),
	readRoute(apiPathImages, "docker", "List images"),
	writeRoute(http.MethodPost, apiPathImagesUploads, "docker", "docker.image.upload", "Start an image build context or archive upload"),
	exemptRoute(http.MethodPut, apiPathImagesUploads+"/{upload_id}/chunks/{index}", "docker", ExemptUploadSession, "Send one chunk of an image archive upload"),
	exemptRoute(http.MethodPost, apiPathImagesUploads+"/{upload_id}/complete", "docker",
		ExemptUploadSession, "Commit an image archive upload"),
	exemptRoute(http.MethodDelete, apiPathImagesUploads+"/{upload_id}", "docker",
		ExemptStopLoss, "Cancel an image archive upload"),
	writeRoute(http.MethodPost, apiPathImagesSave, "docker", "docker.image", "Export one image to a tar"),
	writeRoute(http.MethodPost, apiPathImagesPull, "docker", "docker.image.pull", "Pull one image synchronously"),
	writeRoute(http.MethodPost, apiPathImagesPullStart, "docker", "docker.image.pull", "Start an asynchronous image pull"),
	readRoute(apiPathImagesPullStatus, "docker", "Read the running image pull"),
	writeRoute(http.MethodPost, apiPathImagesPullCancel, "docker", "docker.image.pull.cancel", "Cancel the running image pull"),
	writeRoute(http.MethodPost, apiPathImagesPush, "docker", "docker.image.push", "Push one image"),
	readRoute(apiPathImagesPushStatus, "docker", "Read the running image push"),
	writeRoute(http.MethodPost, apiPathImagesPushCancel, "docker", "docker.image.push.cancel", "Cancel the running image push"),
	writeRoute(http.MethodPost, apiPathImages+"/tag", "docker", "docker.image", "Tag one image"),
	writeRoute(http.MethodPost, apiPathImages+"/prune", "docker", "docker.image.prune", "Prune dangling images"),
	writeRoute(http.MethodPost, apiPathBuildCachePrune, "docker", "docker.build.prune", "Prune the build cache"),
	readRouteAs(MediaBinary, apiPathImagesExports+"/{name}/download", "docker", "Download one image export"),
	writeRoute(http.MethodDelete, apiPathImages+"/{ref}", "docker", "docker.image.remove", "Remove one image"),
	readRoute(apiPathNetworks, "docker", "List networks"),
	writeRoute(http.MethodPost, apiPathNetworks, "docker", "docker.network", "Create a network"),
	writeRoute(http.MethodPost, apiPathNetworksPrune, "docker", "docker.network.prune", "Prune unused networks"),
	writeRoute(http.MethodDelete, apiPathNetworks+"/{id}", "docker", "docker.network.delete", "Remove a network"),
	readRoute(apiPathVolumes, "docker", "List volumes"),
	writeRoute(http.MethodPost, apiPathVolumes, "docker", "docker.volume", "Create a volume"),
	writeRoute(http.MethodPost, apiPathVolumesPrune, "docker", "docker.volume.prune", "Prune unused volumes"),
	writeRoute(http.MethodDelete, apiPathVolumes+"/{name}", "docker", "docker.volume.delete", "Remove a volume"),
	readRoute(apiPathCompose, "docker", "List compose projects"),
	readRoute(apiPathComposeStorage, "docker", "Read the Docker storage roots"),
	readRoute(apiPathCompose+"/{project}/file", "docker", "Read one compose file"),
	readRoute(apiPathCompose+"/{project}/logs", "docker", "Read the logs of one compose project"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/apply", "docker", "docker.compose", "Apply one compose file"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/up", "docker", "docker.compose", "Start one compose project"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/down", "docker", "docker.compose.down", "Stop one compose project"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/pull", "docker", "docker.compose", "Pull the images of one compose project and update it"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/rebuild", "docker", "docker.compose.rebuild", "Recreate one compose project"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/restart", "docker", "docker.compose", "Restart one compose project"),
	writeRoute(http.MethodPost, apiPathCompose+"/{project}/backup", "docker", "docker.compose", "Back up the files of one compose project"),
	// P12-1: the full project bundle (compose files, images, local named
	// volumes, relative binds). Export writes an archive, so it is a write;
	// the download is a binary read with no approval.
	writeRoute(http.MethodPost, apiPathDockerBackupProjects+"/{project}/export", "docker", "docker.backup", "Export one compose project backup bundle"),
	readRouteAs(MediaBinary, apiPathDockerBackupProjects+"/{project}/archives/{name}/download", "docker", "Download one project backup bundle"),
	// P12: a standalone container's bundle. The generated project inside the
	// archive is restored through the unchanged import/restore routes; only the
	// export and download are new.
	writeRoute(http.MethodPost, apiPathDockerBackupContainers+"/{container}/export", "docker", "docker.backup", "Export one standalone container backup bundle"),
	readRouteAs(MediaBinary, apiPathDockerBackupContainers+"/{container}/archives/{name}/download", "docker", "Download one container backup bundle"),
	// P12-3: the import half. Init binds the upload metadata (approval
	// docker.backup); the chunk/complete calls are authorised by the session id
	// the init created. Restore creates the project tree and is its own write.
	writeRoute(http.MethodPost, apiPathDockerBackupImports, "docker", "docker.backup", "Start a project backup bundle import"),
	exemptRoute(http.MethodPut, apiPathDockerBackupImports+"/{id}/chunks/{index}", "docker", ExemptUploadSession, "Send one chunk of a project backup import"),
	exemptRoute(http.MethodPost, apiPathDockerBackupImports+"/{id}/complete", "docker",
		ExemptUploadSession, "Verify a project backup import"),
	readRoute(apiPathDockerBackupImports+"/{id}", "docker", "Read one project backup import"),
	exemptRoute(http.MethodDelete, apiPathDockerBackupImports+"/{id}", "docker", ExemptStopLoss, "Cancel a project backup import"),
	writeRoute(http.MethodPost, apiPathDockerBackupImports+"/{id}/restore", "docker", "docker.backup.restore", "Restore one project backup bundle"),
	writeRoute(http.MethodPut, apiPathCompose+"/{project}", "docker", "docker.compose", "Save one compose project, starting it unless up=false"),
	writeRoute(http.MethodDelete, apiPathCompose+"/{project}", "docker", "docker.compose.remove", "Remove one compose project"),

	readRoute(apiPathRedisStatus, "redis", "Read Redis status"),
	readRoute(apiPathRedisKeys, "redis", "Scan Redis keys"),
	readRoute(apiPathRedisKeys+"/{key}", "redis", "Read one Redis key"),
	writeRoute(http.MethodPost, apiPathRedisKeys, "redis", "redis.key.write", "Create a Redis key"),
	writeRoute(http.MethodPut, apiPathRedisKeys, "redis", "redis.key.write", "Replace one Redis key"),
	writeRoute(http.MethodPost, apiPathRedisKeysDelete, "redis", "redis.key.delete", "Delete Redis keys"),
	writeRoute(http.MethodPost, apiPathRedisKeysExpire, "redis", "redis.key.write", "Set or remove Redis key TTLs"),
	writeRoute(http.MethodPost, apiPathRedisFlush, "redis", "redis.flush", "Flush one Redis database"),
	readRoute(apiPathRedisBackups, "redis", "List Redis backups"),
	writeRoute(http.MethodPost, apiPathRedisBackups, "redis", "redis.backup", "Create a Redis backup"),
	writeRoute(http.MethodDelete, apiPathRedisBackups+"/{name}", "redis", "redis.backup.delete", "Delete one Redis backup"),
	readRouteAs(MediaBinary, apiPathRedisBackups+"/{name}/download", "redis", "Download one Redis backup"),
	readRoute(apiPathRedisConnections, "redis", "List remote Redis connections"),
	writeRoute(http.MethodPost, apiPathRedisConnections, "redis", "redis.connection.write", "Register a remote Redis connection"),
	writeRoute(http.MethodDelete, apiPathRedisConnections+"/{id}", "redis", "redis.connection.delete", "Remove a remote Redis connection"),

	// firewall: the P13-1 read-only four-backend inventory, the P13-2 static
	// write signal and the five fixed-argv rule writes.
	readRoute(apiPathFirewallInventory, "firewall", "Read the host firewall inventory"),
	readRoute(apiPathFirewallCapabilities, "firewall", "Read the firewall write capabilities"),
	writeRoute(http.MethodPost, apiPathFirewallRules, "firewall", "firewall.rule.add", "Add one managed rule group on UFW, iptables, firewalld or nftables"),
	writeRoute(http.MethodDelete, apiPathFirewallRules+"/{id}", "firewall", "firewall.rule.delete", "Delete one managed rule group by marker on every backend"),
	writeRoute(http.MethodPost, apiPathFirewallForwards, "firewall", "firewall.forward.add", "Add one managed DNAT forward on iptables or nftables"),
	writeRoute(http.MethodDelete, apiPathFirewallForwards+"/{id}", "firewall", "firewall.forward.delete", "Delete one managed DNAT forward by marker"),
	writeRoute(http.MethodPost, apiPathFirewallPersist, "firewall", "firewall.persist", "Save the live firewall ruleset"),
	readRoute(apiPathFirewallPersist, "firewall", "Read the last firewall save and persistence tools"),
	writeRoute(http.MethodPost, apiPathFirewallEnable, "firewall", "firewall.enable", "Enable UFW after the SSH guard"),
	writeRoute(http.MethodPost, apiPathFirewallDisable, "firewall", "firewall.disable", "Disable UFW"),
	writeRoute(http.MethodPost, apiPathFirewallPing, "firewall", "firewall.ping", "Toggle ICMP echo replies and persist the sysctl"),
	writeRoute(http.MethodPost, apiPathFirewallBackendSwitch, "firewall", "firewall.backend.switch", "Select the panel management backend"),
	readRoute(apiPathFirewallExport, "firewall", "Export the managed firewall document"),
	writeRoute(http.MethodPost, apiPathFirewallImport, "firewall", "firewall.import", "Import a managed firewall document"),
	exemptRoute(http.MethodPost, apiPathFirewallImportPreview, "firewall", ExemptReadShaped, "Preview a managed firewall import"),
	exemptRoute(http.MethodPost, apiPathFirewallScan, "firewall", ExemptReadShaped, "Scan local listening ports"),
	exemptRoute(http.MethodPost, apiPathFirewallSync, "firewall", ExemptReadShaped, "Reconcile managed firewall markers"),
	exemptRoute(http.MethodPost, apiPathFirewallTakeoverPreview, "firewall", ExemptReadShaped, "Preview a system firewall takeover"),
	writeRoute(http.MethodPost, apiPathFirewallTakeover, "firewall", "firewall.takeover", "Take over the system firewall for one backend"),

	// security: firewall inspect/plan/apply/undo and SSH hardening.
	readRoute(apiPathSecurityFirewall, "security", "Inspect the host firewall"),
	exemptRoute(http.MethodPost, apiPathSecurityFirewallPlan, "security", ExemptDryRun, "Plan a firewall change"),
	writeRoute(http.MethodPost, apiPathSecurityFirewallChanges, "security", "security.firewall.apply", "Schedule a firewall change"),
	readRoute(apiPathSecurityFirewallChanges+"/{id}", "security", "Read one firewall change"),
	exemptRoute(http.MethodPost, apiPathSecurityFirewallChanges+"/{id}/undo", "security", ExemptStopLoss, "Undo one firewall change"),
	writeRoute(http.MethodPost, apiPathSecuritySSH, "security", "security.ssh.harden", "Harden the SSH daemon (dry_run skips approval)"),

	// net: read-shaped connectivity diagnostics and DNS lookup.
	exemptRoute(http.MethodPost, apiPathNetProbe, "net", ExemptReadShaped, "Probe connectivity (ping/tcp/http)"),
	readRoute(apiPathNetDNS, "net", "Resolve DNS"),

	// cmd: fixed read-only diagnostics and an allowlisted controlled command.
	exemptRoute(http.MethodPost, apiPathCmdDiag, "cmd", ExemptReadShaped, "Run one fixed read-only diagnostic command"),
	writeRoute(http.MethodPost, apiPathCmdRun, "cmd", "cmd.run", "Run one allowlisted command"),

	// cron: tasks, actions, run history.
	readRoute(apiPathCronTasks, "cron", "List scheduled tasks"),
	writeRoute(http.MethodPost, apiPathCronTasks, "cron", "cron.write", "Create a scheduled task"),
	readRoute(apiPathCronTasks+"/{id}", "cron", "Read one scheduled task"),
	writeRoute(http.MethodPut, apiPathCronTasks+"/{id}", "cron", "cron.write", "Replace one scheduled task"),
	writeRoute(http.MethodDelete, apiPathCronTasks+"/{id}", "cron", "cron.write", "Delete one scheduled task"),
	writeRoute(http.MethodPost, apiPathCronTasks+"/{id}/enable", "cron", "cron.write", "Enable one scheduled task"),
	writeRoute(http.MethodPost, apiPathCronTasks+"/{id}/disable", "cron", "cron.write", "Disable one scheduled task"),
	writeRoute(http.MethodPost, apiPathCronTasks+"/{id}/run", "cron", "cron.run", "Run one scheduled task now"),
	readRoute(apiPathCronRuns, "cron", "List scheduled-task runs"),

	// database: programs, servers, schemas, users, grants, backups.
	readRoute(apiPathDatabasePrograms, "databases", "List installed database programs"),
	readRoute(apiPathDatabasePrograms+"/{id}", "databases", "Read one installed database program"),
	writeRoute(http.MethodPost, apiPathDatabasePrograms+"/{id}/admin-connection", "databases", "database.program.admin", "Initialize the admin connection of one installed database program"),
	readRoute(apiPathDatabaseServers, "databases", "List registered database servers"),
	writeRoute(http.MethodPost, apiPathDatabaseServers, "databases", "database.write", "Register a database server"),
	readRoute(apiPathDatabaseServers+"/{id}", "databases", "Read one database server"),
	writeRoute(http.MethodPut, apiPathDatabaseServers+"/{id}", "databases", "database.write", "Replace one database server"),
	writeRoute(http.MethodDelete, apiPathDatabaseServers+"/{id}", "databases", "database.delete", "Remove one database server"),
	readRoute(apiPathDatabaseServers+"/{id}/users", "databases", "List accounts of one server"),
	writeRoute(http.MethodPost, apiPathDatabaseServers+"/{id}/users", "databases", "database.user", "Create one account"),
	writeRoute(http.MethodDelete, apiPathDatabaseServers+"/{id}/users/{user}", "databases", "database.user.delete", "Drop one account"),
	readRoute(apiPathDatabaseServers+"/{id}/users/{user}/grants", "databases", "List grants of one account"),
	writeRoute(http.MethodPost, apiPathDatabaseServers+"/{id}/users/{user}/grants", "databases", "database.grant", "Grant privileges to one account"),
	writeRoute(http.MethodDelete, apiPathDatabaseServers+"/{id}/users/{user}/grants", "databases", "database.grant.delete", "Revoke privileges from one account"),
	writeRoute(http.MethodPut, apiPathDatabaseServers+"/{id}/users/{user}/password", "databases", "database.password", "Change the password of one account"),
	writeRoute(http.MethodPost, apiPathDatabaseServers+"/{id}/root-password", "databases", "database.password", "Reset the superuser password of one server"),
	readRoute(apiPathDatabaseServers+"/{id}/databases", "databases", "List schemas of one server"),
	writeRoute(http.MethodPost, apiPathDatabaseServers+"/{id}/databases", "databases", "database.write", "Create one schema"),
	readRoute(apiPathDatabaseDatabases+"/{id}", "databases", "Read one database"),
	readRoute(apiPathDatabaseDatabases+"/{id}/schema", "databases", "Read catalogue metadata of one database"),
	writeRoute(http.MethodDelete, apiPathDatabaseDatabases+"/{id}", "databases", "database.delete", "Remove one database"),
	readRoute(apiPathDatabaseDatabases+"/{id}/backups", "databases", "List backups of one database"),
	writeRoute(http.MethodPost, apiPathDatabaseDatabases+"/{id}/backups", "databases", "database.backup", "Queue one database dump"),
	readRoute(apiPathDatabaseBackups+"/{id}", "databases", "Read one database backup"),
	writeRoute(http.MethodDelete, apiPathDatabaseBackups+"/{id}", "databases", "database.backup.delete", "Retire one database backup"),
	readRouteAs(MediaBinary, apiPathDatabaseBackups+"/{id}/download", "databases", "Download one database backup"),
	writeRoute(http.MethodPost, apiPathDatabaseBackups+"/{id}/restore", "databases", "database.restore", "Restore one database backup"),
	readRoute(apiPathDatabaseServers+"/{id}/backups", "databases", "List full-instance backups of one server"),
	writeRoute(http.MethodPost, apiPathDatabaseServers+"/{id}/export", "databases", "database.export", "Queue one full-instance SQL export"),
	writeRoute(http.MethodPost, apiPathDatabaseDatabases+"/{id}/export", "databases", "database.export", "Queue one schema SQL export"),
	writeRoute(http.MethodPost, apiPathDatabaseDatabases+"/{id}/import", "databases", "database.import", "Import a staged SQL file into one schema"),
	readRoute(apiPathDatabasePrefix+"imports", "databases", "Read the agent import staging directory"),
}

// AgentRoutes returns the inventory. The slice is copied so a caller cannot
// reorder the source of truth.
func AgentRoutes() []Route {
	out := make([]Route, len(agentRoutes))
	copy(out, agentRoutes)
	return out
}

// routeMethods is the method set the manifest accepts.
var routeMethods = map[string]bool{
	http.MethodGet: true, http.MethodPost: true, http.MethodPut: true,
	http.MethodPatch: true, http.MethodDelete: true,
}
