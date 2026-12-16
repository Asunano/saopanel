package agentcore

// The approval tool-id catalogue. Every routed write names one of these ids in
// its approval token and the verifier compares the claim verbatim (§4.5), so the
// strings are a wire contract shared with the panel, not an internal label.
//
// The catalogue sits beside api_approval.go rather than inside it: the gate is at
// the 400-line architecture budget (lintarch rule 8) and these ids are the one
// part of the approval surface that grows with every new route, so they are the
// natural "types" half of the split.

import (
	"encoding/json"
	"net/http"
	"strings"

	"saopanel/internal/firewallrules"
)

// Tool ids of the file surface (§4.5); the verifier compares them verbatim.
const (
	apiToolFilesWrite        = "files.write"
	apiToolFilesMkdir        = "files.mkdir"
	apiToolFilesRename       = "files.rename"
	apiToolFilesCopy         = "files.copy"
	apiToolFilesChmod        = "files.chmod"
	apiToolFilesChown        = "files.chown"
	apiToolFilesDelete       = "files.delete"
	apiToolFilesTrashRestore = "files.trash.restore"
	apiToolFilesTrashPurge   = "files.trash.purge"
	// Tool ids of the site surface (§3.7); each certificate/backup token is its own (P3c).
	apiToolSitesCreate           = "sites.create"
	apiToolSitesUpdate           = "sites.update"
	apiToolSitesDelete           = "sites.delete"
	apiToolSitesRestore          = "sites.restore"
	apiToolSitesCertificate      = "sites.certificate"
	apiToolSitesCertificateIssue = "sites.certificate.issue"
	apiToolSitesBackup           = "sites.backup"
	apiToolSitesBackupClone      = "sites.backup.clone"
	apiToolSitesBackupDelete     = "sites.backup.delete"
	apiToolSitesBackupRestore    = "sites.backup.restore"
	// P4d-6: the site-database bindings. The bind is a plain write; the unbind is
	// destructive and its confirm is the database id from the path.
	apiToolSitesDatabase       = "sites.database"
	apiToolSitesDatabaseDelete = "sites.database.delete"
	apiToolSystemProcessKill   = "system.process.kill" // §9.8 approval id; the protocol tool is system.process_kill
	// Docker/security tool ids (§9.9, §9.11); legacy ids stay sec.*.
	apiToolDockerContainer       = "docker.container"
	apiToolDockerContainerRemove = "docker.container.remove"
	apiToolDockerImagePull       = "docker.image.pull"        // sync pull and async pull.start
	apiToolDockerImagePullCancel = "docker.image.pull.cancel" // stop the running async pull
	apiToolDockerImagePush       = "docker.image.push"        // start one async registry push
	apiToolDockerImagePushCancel = "docker.image.push.cancel" // stop the running push
	apiToolDockerImageUpload     = "docker.image.upload"      // P7: start an inbox image archive transfer
	apiToolDockerImageRemove     = "docker.image.remove"      // destructive; confirm is the reference
	apiToolDockerImagePrune      = "docker.image.prune"       // destructive; confirm is the literal prune
	apiToolDockerCompose         = "docker.compose"           // P4a-7c: save and apply one compose project
	apiToolDockerComposeDown     = "docker.compose.down"      // P4a-7c: destructive; confirm is the project
	apiToolDockerComposeRemove   = "docker.compose.remove"
	apiToolDockerComposeRebuild  = "docker.compose.rebuild" // P4a-7d: destructive; confirm is the project
	// P12-1: exporting a project bundle writes an archive under the agent's own
	// docker/backups/projects tree. It reads images and volumes, but the new
	// file is a host write, so the id is write-class rather than a read.
	apiToolDockerBackup = "docker.backup"
	// P12-3: restoring a bundle creates a project directory, volumes, images
	// and optionally containers. It is a write: the archive is validated
	// before this token is spent, and the restore never overwrites an object.
	apiToolDockerBackupRestore = "docker.backup.restore"
	apiToolDockerHostInstall   = "docker.host.install"
	// P9-3: the daemon.json settings write and the engine uninstall. Mirror is
	// a configuration write; uninstall removes packages and optionally data, so
	// it repeats "UNINSTALL DOCKER" in the body (§4.7).
	apiToolDockerHostMirror    = "docker.host.mirror"
	apiToolDockerHostUninstall = "docker.host.uninstall"
	apiToolDockerHostService   = "docker.host.service"
	apiToolLogsLifecyclePut    = "logs.lifecycle.write"
	apiToolLogsLifecycleRun    = "logs.lifecycle.run"
	apiToolPanelBackupRun      = "logs.panel_backup.run"
	apiToolClientsWrite        = "clients.write"
	apiToolDockerNetwork       = "docker.network" // create one bridge network
	apiToolDockerNetworkDelete = "docker.network.delete"
	apiToolDockerVolume        = "docker.volume" // create one named volume
	apiToolDockerVolumeDelete  = "docker.volume.delete"
	// P9-6: AI chat attachments on the node. Upload binds the directory, the
	// target path and the declared size; delete removes that directory. Both are
	// agent-owned state under state/ai/attachments, never a user path.
	apiToolAIAttachmentUpload    = "ai.attachment.upload"
	apiToolAIAttachmentDelete    = "ai.attachment.delete"
	apiToolSecurityFirewallApply = "security.firewall.apply"
	apiToolSecuritySSHHarden     = "security.ssh.harden"
	apiToolCronWrite             = "cron.write"
	apiToolCronRun               = "cron.run"
	// Tool ids of the database registry (P4d-3). One write id covers the two
	// server mutations and the schema create; one destructive id covers the
	// server and schema deletes; the backup pair is separate because a dump is
	// a child artefact with its own lifecycle (§9.4). P4d-5b adds the restore,
	// which is destructive: it replaces the live schema from an archive.
	apiToolDatabaseWrite        = "database.write"
	apiToolDatabaseDelete       = "database.delete"
	apiToolDatabaseBackup       = "database.backup"
	apiToolDatabaseBackupDelete = "database.backup.delete"
	apiToolDatabaseRestore      = "database.restore"
	// P9-2 M-4: exporting one schema or a whole instance queues the same dump
	// tools a backup uses, so it is a write, not a destructive action. Importing
	// a file replaces live schema content, so it is destructive and repeats the
	// target database id in the body.
	apiToolDatabaseExport = "database.export"
	apiToolDatabaseImport = "database.import"
	// P4d-4: accounts, grants and passwords are engine objects. One write id
	// covers create and grant; the three that change or remove an existing
	// account are destructive and repeat their target (§4.7, §9.4).
	apiToolDatabaseUser        = "database.user"
	apiToolDatabaseUserDelete  = "database.user.delete"
	apiToolDatabaseGrant       = "database.grant"
	apiToolDatabaseGrantDelete = "database.grant.delete"
	apiToolDatabasePassword    = "database.password"
	// P9-2: initializing the admin connection of an installed database program.
	// It stores or replaces the credential a server's whole management session
	// depends on, so it is destructive and its confirm is the program id.
	apiToolDatabaseProgramAdmin = "database.program.admin"
	// P4b-4: refreshing the signed application index. It re-downloads, re-verifies
	// and atomically activates a new catalogue generation, so it is a write; it
	// never touches an installed app, which is why it is not destructive.
	apiToolAppstoreIndex = "appstore.index"
	// P4a-10: minting the one-time terminal ticket behind POST /v1/terminal/tickets.
	// The ticket is a write capability, not a destructive action.
	apiToolTerminalOpen = "terminal.open"
)

// requireToolConfirm is the §4.7 confirm dispatch api_approval.go calls for a
// destructive tool; every other tool keeps the rule its own file implements.
func requireToolConfirm(w http.ResponseWriter, r *http.Request, tool string, body []byte, rid string) bool {
	switch tool {
	case apiToolSitesDatabaseDelete:
		return requireSiteDatabaseConfirm(w, r, rid)
	case apiToolDatabaseDelete, apiToolDatabaseBackupDelete:
		return requireDatabaseConfirm(w, r, tool, rid)
	case apiToolDatabaseRestore:
		return requireDatabaseRestoreConfirm(w, r, body, rid)
	case apiToolDatabaseImport:
		return requireDatabaseImportConfirm(w, r, body, rid)
	case apiToolDatabaseUserDelete, apiToolDatabasePassword, apiToolDatabaseGrantDelete:
		return requireDatabaseUserConfirm(w, r, tool, body, rid)
	case apiToolDatabaseProgramAdmin:
		return requireDatabaseProgramConfirm(w, r, body, rid)
	case apiToolDockerHostInstall:
		return requireDockerHostInstallConfirm(w, r, body, rid)
	case apiToolDockerHostUninstall:
		return requireDockerHostUninstallConfirm(w, r, body, rid)
	case apiToolDockerHostService:
		return requireDockerHostServiceConfirm(w, r, body, rid)
	case apiToolDockerNetworkDelete, apiToolDockerVolumeDelete:
		return requireDockerStorageConfirm(w, r, tool, rid) // both confirm the path name
	case apiToolDockerComposeRemove, apiToolDockerComposeRebuild:
		return requireComposePathConfirm(w, r, rid)
	case apiToolFirewallRuleDelete:
		return requireFirewallDeleteConfirm(w, r, apiPathFirewallRules+"/", rid)
	case apiToolFirewallForwardDelete:
		return requireFirewallDeleteConfirm(w, r, apiPathFirewallForwards+"/", rid)
	case apiToolFirewallEnable:
		return requireFirewallTypedConfirm(w, r, body, firewallrules.ConfirmEnable, rid)
	case apiToolFirewallDisable:
		return requireFirewallTypedConfirm(w, r, body, firewallrules.ConfirmDisable, rid)
	case apiToolFirewallImport:
		return requireFirewallTypedConfirm(w, r, body, firewallrules.ConfirmImport, rid)
	case apiToolFirewallTakeover:
		return requireFirewallTakeoverConfirm(w, r, body, rid)
	case apiToolRedisKeyDelete:
		return requireRedisDeleteKeysConfirm(w, r, body, rid)
	case apiToolRedisFlush:
		return requireRedisFlushConfirm(w, r, body, rid)
	case apiToolRedisBackupDelete:
		return requireRedisBackupDeleteConfirm(w, r, rid)
	case apiToolRedisConnectionDelete:
		return requireRedisConnectionDeleteConfirm(w, r, rid)
	}
	return requireDestructiveConfirm(w, r, tool, body, rid)
}

// requireDatabaseRestoreConfirm is the §4.7 confirm of a restore POST: the body
// repeats the backup id from the path. A restore overwrites the live schema, so
// the approval token alone must not decide which archive is applied — the target
// comes from the route, which makes confirming the wrong id detectable before
// the token is spent.
func requireDatabaseRestoreConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, rid string) bool {
	segs, ok := databasePathSegments(r.URL.Path)
	if !ok || segs == nil || len(segs) != 3 || segs[0] != databaseRouteBackups ||
		segs[2] != databaseBackupRestoreRoute {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target id to confirm")
	}
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
		return writeConfirmError(w, rid, "confirm_required",
			`restoring a database must repeat the backup id in the body's "confirm" field`)
	}
	confirm := strings.TrimSpace(*payload.Confirm)
	if confirm == "" {
		return writeConfirmError(w, rid, "confirm_required",
			`restoring a database must repeat the backup id in the body's "confirm" field`)
	}
	if confirm != segs[1] {
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the backup this call restores")
	}
	return true
}

// requireDatabaseImportConfirm is the §4.7 confirm of a file import: the body
// repeats the database id from the path. The uploaded archive is staged under
// the agent's import directory; the import itself replaces rows in the target
// schema, so the approval token alone must not decide which schema is written.
func requireDatabaseImportConfirm(w http.ResponseWriter, r *http.Request,
	body []byte, rid string) bool {
	segs, ok := databasePathSegments(r.URL.Path)
	if !ok || segs == nil || len(segs) != 3 || segs[0] != databaseRouteDatabases ||
		segs[2] != databaseRouteImport {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target id to confirm")
	}
	var payload struct {
		Confirm *string `json:"confirm"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
		return writeConfirmError(w, rid, "confirm_required",
			`importing a database file must repeat the database id in the body's "confirm" field`)
	}
	return requireConfirmEqual(w, rid, *payload.Confirm, segs[1],
		`importing a database file must repeat the database id in the body's "confirm" field`)
}

// requireDatabaseUserConfirm is the §4.7 confirm of the three destructive
// account calls. The account always comes from the path, never from the body: a
// wrong target is then detectable before the approval token is spent. A dropped
// account repeats the user name; a password change repeats it too; a revoke
// repeats "user@database" (§9.4), because the grant it removes is scoped by both.
func requireDatabaseUserConfirm(w http.ResponseWriter, r *http.Request,
	tool string, body []byte, rid string) bool {
	segs, ok := databasePathSegments(r.URL.Path)
	if !ok || segs == nil || len(segs) < 4 || segs[0] != databaseRouteServers ||
		segs[2] != databaseRouteUsers {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target user to confirm")
	}
	user := segs[3]
	switch tool {
	case apiToolDatabaseUserDelete:
		return requireConfirmEqual(w, rid, r.URL.Query().Get("confirm"), user,
			"deleting a database user must repeat the user name in the query's confirm")
	case apiToolDatabasePassword:
		var payload struct {
			Confirm *string `json:"confirm"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || payload.Confirm == nil {
			return writeConfirmError(w, rid, "confirm_required",
				`changing a password must repeat the user name in the body's "confirm" field`)
		}
		return requireConfirmEqual(w, rid, *payload.Confirm, user,
			`changing a password must repeat the user name in the body's "confirm" field`)
	case apiToolDatabaseGrantDelete:
		var payload struct {
			Database string `json:"database"`
			Confirm  string `json:"confirm"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || strings.TrimSpace(payload.Database) == "" {
			return writeConfirmError(w, rid, "confirm_required",
				"revoking a grant must name the database in the request body")
		}
		target := user + "@" + strings.TrimSpace(payload.Database)
		confirm := r.URL.Query().Get("confirm")
		if strings.TrimSpace(confirm) == "" {
			confirm = payload.Confirm
		}
		return requireConfirmEqual(w, rid, confirm, target,
			`revoking a grant must repeat "user@database" in the confirm field`)
	default:
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target user to confirm")
	}
}

// requireConfirmEqual is the shared compare: empty is confirm_required, a
// different value is confirm_mismatch.
func requireConfirmEqual(w http.ResponseWriter, rid, confirm, target, missing string) bool {
	confirm = strings.TrimSpace(confirm)
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required", missing)
	case confirm != target:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the target of this call")
	default:
		return true
	}
}

// requireDatabaseConfirm is the §4.7 confirm of the two database deletes: the
// target id is repeated in the query's confirm, because a DELETE carries no
// body. The target comes from the route, so confirming the wrong id is detected
// before the approval token is spent.
func requireDatabaseConfirm(w http.ResponseWriter, r *http.Request, tool, rid string) bool {
	target, ok := databaseConfirmTarget(tool, r.URL.Path)
	if !ok {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target id to confirm")
	}
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"deleting a database object must repeat its id in the query's confirm")
	case confirm != target:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the target of this call")
	default:
		return true
	}
}

// databaseConfirmTarget derives the id a destructive database call confirms from
// the route shape; a shape this table cannot map answers 422, never "any
// non-empty confirm".
func databaseConfirmTarget(tool, path string) (string, bool) {
	segs, ok := databasePathSegments(path)
	if !ok || segs == nil {
		return "", false
	}
	switch tool {
	case apiToolDatabaseDelete:
		if len(segs) == 2 && (segs[0] == databaseRouteServers || segs[0] == databaseRouteDatabases) {
			return segs[1], true
		}
	case apiToolDatabaseBackupDelete:
		if len(segs) == 2 && segs[0] == databaseRouteBackups {
			return segs[1], true
		}
	}
	return "", false
}

// requireSiteDatabaseConfirm is the §4.7 confirm of
// DELETE /v1/sites/{id}/databases/{database_id}: the query's confirm repeats the
// database id from the path. A DELETE carries no body, and the target comes from
// the route, so confirming the wrong id is detected before the token is spent.
func requireSiteDatabaseConfirm(w http.ResponseWriter, r *http.Request, rid string) bool {
	segs, ok := sitePathSegments(r.URL.Path)
	if !ok || !validSiteSegments(segs) || len(segs) != 3 || segs[1] != siteRouteDatabases {
		return writeConfirmError(w, rid, "confirm_required",
			"this destructive call has no target id to confirm")
	}
	confirm := strings.TrimSpace(r.URL.Query().Get("confirm"))
	switch {
	case confirm == "":
		return writeConfirmError(w, rid, "confirm_required",
			"unbinding a database must repeat its id in the query's confirm")
	case confirm != segs[2]:
		return writeConfirmError(w, rid, "confirm_mismatch",
			"confirm does not name the database this call unbinds")
	default:
		return true
	}
}

// init adds the binding tools to the risk table. The table is declared with the
// approval gate; the tool catalogue that knows these routes is this file, so the
// risk class stays beside the tool id instead of editing the gate's literal.
func init() {
	toolRiskTable[apiToolDockerHostInstall] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerHostMirror] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerHostUninstall] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerHostService] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerComposeRebuild] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerBackup] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerBackupRestore] = apiApprovalRiskWrite
	toolRiskTable[apiToolLogsLifecyclePut] = apiApprovalRiskWrite
	toolRiskTable[apiToolLogsLifecycleRun] = apiApprovalRiskWrite
	toolRiskTable[apiToolPanelBackupRun] = apiApprovalRiskWrite
	toolRiskTable[apiToolClientsWrite] = apiApprovalRiskWrite
	toolRiskTable[apiToolSitesDatabase] = apiApprovalRiskWrite
	toolRiskTable[apiToolSitesDatabaseDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDatabaseUser] = apiApprovalRiskWrite
	toolRiskTable[apiToolDatabaseUserDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDatabaseGrant] = apiApprovalRiskWrite
	toolRiskTable[apiToolDatabaseGrantDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDatabasePassword] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDatabaseProgramAdmin] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDatabaseImport] = apiApprovalRiskDestructive
	toolRiskTable[apiToolAppstoreIndex] = apiApprovalRiskWrite
	toolRiskTable[apiToolTerminalOpen] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerNetwork] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerNetworkDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerVolume] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerVolumeDelete] = apiApprovalRiskDestructive
	toolRiskTable[apiToolDockerImagePush] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerImagePushCancel] = apiApprovalRiskWrite
	toolRiskTable[apiToolDockerImagePullCancel] = apiApprovalRiskWrite
}
