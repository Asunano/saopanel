package protocol

// P12-3: importing a Docker project backup bundle. A bundle is uploaded in
// chunks into an agent-owned staging directory, validated there, and only then
// restored. Nothing on this surface accepts a host path: the import id names
// the one staging file the agent created, and every project/volume/bind target
// is derived from the manifest the validator accepted.

import "time"

// Import session states. They are stable strings: the BFF and the browser poll
// them, and a state the page does not know must be a visible "unknown", not a
// silent success.
const (
	DockerBackupImportOpen      = "open"
	DockerBackupImportReady     = "ready"
	DockerBackupImportRestoring = "restoring"
	DockerBackupImportDone      = "done"
	DockerBackupImportFailed    = "failed"
	DockerBackupImportCancelled = "cancelled"
)

// Volume policies of one restore. Reject is the default; skip leaves an
// existing volume untouched and records the skip.
const (
	DockerBackupVolumeReject = "reject"
	DockerBackupVolumeSkip   = "skip"
)

// DockerBackupConflict is one preflight finding. Kind is project, volume,
// bind, image, port or arch; the restore refuses to write while any exists,
// unless the caller chose the matching policy. Ports answers "which ports are
// published right now" for a port conflict, so a caller can pick an override
// without parsing Detail.
type DockerBackupConflict struct {
	Kind   string                    `json:"kind"`
	Name   string                    `json:"name"`
	Detail string                    `json:"detail"`
	Ports  []DockerBackupPortMapping `json:"ports,omitempty"`
}

// DockerBackupPortMapping is one published host port as the bundle writes it:
// which compose file and service publish it, the bind address, the host and
// container sides (a range stays one mapping), and the compose spelling. It is
// reported by the preflight and by the restore answer.
type DockerBackupPortMapping struct {
	File      string `json:"file"`
	Service   string `json:"service"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Proto     string `json:"proto"`
	Container string `json:"container,omitempty"`
	Raw       string `json:"raw,omitempty"`
}

// DockerBackupPortOverride rewrites one published host port of the bundle
// before the restored compose file is written. File is one of the bundle's
// compose side files (default compose.yaml); Service narrows the search when a
// port is published more than once; Old and New are a host port ("8090") or a
// host:container pair ("8090:80"), optionally with a /tcp or /udp suffix. Only
// the host side changes: the container port is the service's own.
type DockerBackupPortOverride struct {
	File    string `json:"file,omitempty"`
	Service string `json:"service,omitempty"`
	Old     string `json:"old"`
	New     string `json:"new"`
}

// DockerBackupPathOwnership sets the uid and/or gid of one bind or volume. A
// nil field keeps the value the restore would otherwise use, so {"uid": 1000}
// changes only the owner. Name is the manifest's bind source ("./data") or the
// manifest's volume name ("demo_dbdata").
type DockerBackupPathOwnership struct {
	Name string `json:"name"`
	UID  *int   `json:"uid,omitempty"`
	GID  *int   `json:"gid,omitempty"`
}

// DockerBackupImportCompleteRequest is the body of POST
// /v1/docker/backups/imports/{id}/complete. Password is only required when the
// staged archive is encrypted; it is never stored or echoed.
type DockerBackupImportCompleteRequest struct {
	Password string `json:"password,omitempty"`
}

// DockerBackupImportStatus is GET /v1/docker/backups/imports/{id} and the
// complete answer. Manifest is populated once validation passed; Restore after
// a restore attempt. Error carries the failure reason of a failed import.
type DockerBackupImportStatus struct {
	ImportID  string `json:"import_id"`
	State     string `json:"state"`
	Filename  string `json:"filename"`
	Size      int64  `json:"size"`
	Received  int64  `json:"received"`
	SHA256    string `json:"sha256,omitempty"`
	Encrypted bool   `json:"encrypted"`
	// Manifest is the validated manifest. It is nil before validation.
	Manifest *DockerBackupManifest `json:"manifest,omitempty"`
	// Conflicts is the last preflight result. A restore that found conflicts
	// answers them here as well as in its own error body.
	Conflicts []DockerBackupConflict     `json:"conflicts,omitempty"`
	Restore   *DockerBackupRestoreResult `json:"restore,omitempty"`
	Error     string                     `json:"error,omitempty"`
	CreatedAt time.Time                  `json:"created_at"`
	ExpiresAt time.Time                  `json:"expires_at"`
}

// DockerBackupRestoreRequest is POST
// /v1/docker/backups/imports/{id}/restore. Project optionally renames the
// imported project; Start runs `docker compose up -d` after the files are in
// place; VolumePolicy is reject (default) or skip. The archive password is
// supplied at complete, where the bundle is validated, never here.
//
// PortOverrides rewrites published host ports in the restored compose file only
// (the archive is never modified); UID/GID and the two ownership lists change
// the owner of newly restored data. Every field is optional: an empty body means
// "restore exactly what the manifest says".
type DockerBackupRestoreRequest struct {
	Project         string                      `json:"project,omitempty"`
	Start           bool                        `json:"start"`
	VolumePolicy    string                      `json:"volume_policy,omitempty"`
	PortOverrides   []DockerBackupPortOverride  `json:"port_overrides,omitempty"`
	UID             *int                        `json:"uid,omitempty"`
	GID             *int                        `json:"gid,omitempty"`
	BindOwnership   []DockerBackupPathOwnership `json:"bind_ownership,omitempty"`
	VolumeOwnership []DockerBackupPathOwnership `json:"volume_ownership,omitempty"`
}

// DockerBackupRestoreObject is one image, volume or bind as restored.
type DockerBackupRestoreObject struct {
	Name   string `json:"name"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

// DockerBackupRestorePort is one applied port override: the mapping's service
// and file, and the host token before and after the rewrite.
type DockerBackupRestorePort struct {
	File      string `json:"file"`
	Service   string `json:"service"`
	Host      string `json:"host"`
	Proto     string `json:"proto"`
	Container string `json:"container,omitempty"`
	Old       string `json:"old"`
	New       string `json:"new"`
}

// DockerBackupRestoreOwnership is the ownership applied to one restored bind or
// volume. Source is manifest (the bundle's own value), global (the request's
// uid/gid) or bind_ownership / volume_ownership. UID and GID are absent when
// the bundle's per-entry values were kept; Files counts the entries whose owner
// this run changed.
type DockerBackupRestoreOwnership struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Source string `json:"source"`
	UID    *int   `json:"uid,omitempty"`
	GID    *int   `json:"gid,omitempty"`
	Files  int    `json:"files,omitempty"`
}

// DockerBackupRestoreResult is the restore answer. RolledBack is true when a
// failure removed everything this run had created; RollbackErrors lists the
// cleanups that could not be completed (the images are always kept: they are
// reusable and were not created by this run). PublishedPorts is the bundle's
// own port set (before overrides), so a conflict answer still says what the
// archive publishes; PortChanges lists the rewrites actually written.
type DockerBackupRestoreResult struct {
	ImportID       string                         `json:"import_id"`
	Project        string                         `json:"project"`
	ProjectDir     string                         `json:"project_dir"`
	Started        bool                           `json:"started"`
	Images         []DockerBackupRestoreObject    `json:"images,omitempty"`
	Volumes        []DockerBackupRestoreObject    `json:"volumes,omitempty"`
	Binds          []DockerBackupRestoreObject    `json:"binds,omitempty"`
	Files          []string                       `json:"files,omitempty"`
	PublishedPorts []DockerBackupPortMapping      `json:"published_ports,omitempty"`
	PortChanges    []DockerBackupRestorePort      `json:"port_changes,omitempty"`
	Ownership      []DockerBackupRestoreOwnership `json:"ownership,omitempty"`
	Conflicts      []DockerBackupConflict         `json:"conflicts,omitempty"`
	Warnings       []string                       `json:"warnings,omitempty"`
	Unsupported    []string                       `json:"unsupported,omitempty"`
	RolledBack     bool                           `json:"rolled_back"`
	RollbackErrors []string                       `json:"rollback_errors,omitempty"`
}
