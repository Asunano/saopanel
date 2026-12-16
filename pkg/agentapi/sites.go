package agentapi

import "time"

// Site is one site as the agent's node database holds it (P3a). It is a plain
// projection of the sp_sites row: the response never reads the filesystem, so a
// site whose conf is missing on disk still appears here.
//
// Two version numbers, two meanings (agent-api §7.6):
//   - Version is the concurrency version, the sp_sites.resource_version column.
//     It is the number in ETag and the one a write precondition compares.
//   - ConfigVersion is the configuration version, the sp_sites.version column.
//     It moves only when a rendered configuration commits.
//
// Listen is the sp_sites.listen_port column under the contract name `listen`
// (agent-api `Site.listen`, panel site JSON). The site model still assumes port
// 80 only, but the field is carried so a later runtime change does not need a
// contract change.
//
// The DB column `resource_version` is not repeated in JSON: OpenAPI `Site` is
// additionalProperties:false and Version is already its projection (agent-api
// §7.6). A client must branch on Version/ETag, never on a raw column echo.
type Site struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Domains         []string  `json:"domains"`
	Root            string    `json:"root"`
	Runtime         string    `json:"runtime"`
	Listen          int       `json:"listen"`
	Version         int       `json:"version"`
	ConfigVersion   int       `json:"config_version"`
	ETag            string    `json:"etag"`
	Template        string    `json:"template"`
	TemplateVersion int       `json:"template_version"`
	TLS             bool      `json:"tls"`
	ForceHTTPS      bool      `json:"force_https"`
	HSTS            bool      `json:"hsts"`
	PHPVersion      string    `json:"php_version"`
	Upstream        string    `json:"upstream"`
	Category        string    `json:"category"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SiteCreate is the body of POST /v1/sites (P3b-3). It is the writable subset
// of Site: the fields a client chooses. Everything the agent owns — version,
// resource_version, etag and the timestamps — is absent on purpose, so a body
// that tries to set them is a decoding problem rather than a silent overwrite.
//
// The zero values are meaningful: Runtime "" becomes static, Listen 0 becomes
// 80, Root "" becomes <web_root>/<id>, and Template/TemplateVersion 0 are
// resolved from the runtime. site.Normalize does that filling, not this DTO,
// because the same rules already guard every other site writer.
//
// Name may be empty (it falls back to the id) and Category may be empty (it
// falls back to the default), which is why they are `omitempty`: a client
// sending the form's untouched fields gets the documented defaults instead of
// an empty string stored in the row.
type SiteCreate struct {
	ID       string   `json:"id"`
	Name     string   `json:"name,omitempty"`
	Domains  []string `json:"domains"`
	Root     string   `json:"root,omitempty"`
	Runtime  string   `json:"runtime,omitempty"`
	Listen   int      `json:"listen,omitempty"`
	Template string   `json:"template,omitempty"`
	// TemplateVersion pins the template generation. Zero means "the current
	// one", which is what a form that never mentions templates gets.
	TemplateVersion int    `json:"template_version,omitempty"`
	TLS             bool   `json:"tls,omitempty"`
	ForceHTTPS      bool   `json:"force_https,omitempty"`
	HSTS            bool   `json:"hsts,omitempty"`
	PHPVersion      string `json:"php_version,omitempty"`
	Upstream        string `json:"upstream,omitempty"`
	Category        string `json:"category,omitempty"`
}

// SiteUpdate is the body of PUT /v1/sites/{id} (P3b-4). The update is a full
// replace of the same writable fields a create accepts, so it reuses SiteCreate
// instead of restating the form: a field the create can write must not be
// silently dropped by an update, and the two bodies cannot drift apart.
//
// Two differences from a create:
//   - ID is optional here. The path names the target; a body that repeats an id
//     must repeat the same one (the handler answers 422 id_mismatch otherwise),
//     because an update may never move a site to another id.
//   - ExpectedVersion is §7.2's alternative to If-Match. It is a pointer so
//     "absent" stays distinguishable from 0: absent falls back to the header
//     (428 when neither is present), while 0 is a malformed precondition.
//
// The agent-owned fields (version, etag, timestamps) are still absent, exactly
// as in SiteCreate: a body that tries to set them is ignored rather than
// allowed to overwrite the concurrency version it is supposed to name.
type SiteUpdate struct {
	SiteCreate
	ExpectedVersion *int `json:"expected_version,omitempty"`
}

// SiteCertificateIssue is the body of POST /v1/sites/{id}/certificates (P3c):
// issue a certificate for the site, or renew the one it already has. The
// domains are not in the body — the agent reads them from the site row, so a
// request cannot obtain a certificate for names the site does not serve.
//
// Email is the ACME account contact the agent registers or reuses; Directory
// overrides the ACME directory for a test CA and is empty in production.
// Neither field is stored in a site column: they are inputs to this issuance.
type SiteCertificateIssue struct {
	Email     string `json:"email"`
	Directory string `json:"directory,omitempty"`
}

// SiteCertificateSettings is the body of PUT
// /v1/sites/{id}/certificates/settings (P3c). The route is a sub-operation of
// the site update — the two flags are sp_sites columns the rendered
// configuration carries — so it runs the same six-step write under the same
// tool, sites.update.
//
// The switches are pointers because "absent" and "false" are different
// requests: absent keeps the stored flag, false clears it. At least one must be
// present; a body with neither is 422 args_invalid, because a version that
// bumps for a no-op is a lie in the history. Issuing or renewing a certificate
// never comes through here: that is the certificate route's state machine, and
// the certificate row's updated_at deliberately does not move on this write.
type SiteCertificateSettings struct {
	ForceHTTPS *bool `json:"force_https,omitempty"`
	HSTS       *bool `json:"hsts,omitempty"`
	// ExpectedVersion is §7.2's body alternative to If-Match, exactly as on the
	// full replace this route shares its core with.
	ExpectedVersion *int `json:"expected_version,omitempty"`
}

// SiteList is the payload of GET /v1/sites. Items is always an array (never
// null) and sorted by id, so two agents cannot disagree about order. P3a has no
// pagination: the node holds a few hundred sites at most, so every call returns
// the whole list and HasMore is always false. next_cursor is omitted rather
// than sent as null, which the SiteList schema allows (§6.2 makes it optional).
//
// WebRoot and ConfDir are the node's site layout, not a property of any one
// site: the directory site roots are created under and the directory the
// rendered site files live in. They are metadata the panel needs before it has
// read a site — a create form has to name the prefix it is about to use, and a
// path label has to show where a file will land. They are the same values the
// agent writes with (SiteOptions.WebRoot/ConfDir), so a panel that echoes them
// cannot disagree with the agent about where a site lives.
type SiteList struct {
	Items   []Site `json:"items"`
	HasMore bool   `json:"has_more"`
	WebRoot string `json:"web_root"`
	ConfDir string `json:"conf_dir"`
}

// DomainSites is the site domain name in Capabilities.Domains. It lives here,
// with the site DTOs, because the domain lands together with the endpoints:
// types.go names the first three domains and every later one is added with its
// payload types instead of in a central list.
const DomainSites = "sites"

// SiteVersion is one immutable entry of a site's configuration history
// (sp_site_versions). Here `version` is the *configuration* version, not the
// concurrency version a Site carries (§7.6); the two numbers are unrelated and
// the panel must not compare them.
//
// Conf is the rendered configuration bytes. A list never returns it (a history
// page would carry megabytes of nginx config it does not render), a single
// version does; the omitted field and an empty conf are the same on the wire,
// which is harmless because a committed version always has bytes.
//
// The row is immutable, so the ETag is derived from the primary key alone:
// "sitever:<site>:<version>".
type SiteVersion struct {
	SiteID          string     `json:"site_id"`
	Version         int        `json:"version"`
	Status          string     `json:"status"`
	Template        string     `json:"template"`
	TemplateVersion int        `json:"template_version"`
	Conf            string     `json:"conf,omitempty"`
	SHA256          string     `json:"sha256"`
	BaseVersion     int        `json:"base_version"`
	Actor           string     `json:"actor"`
	Tool            string     `json:"tool"`
	ApprovalID      string     `json:"approval_id,omitempty"`
	Note            string     `json:"note,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	CommittedAt     *time.Time `json:"committed_at,omitempty"`
	ETag            string     `json:"etag"`
}

// SiteVersionList is the payload of GET /v1/sites/{id}/versions. Items is
// always an array and sorted by version descending (newest first). HasMore
// means the node held more versions than the effective limit; there is no
// cursor yet, so a client that sees it should raise `limit` (max 500).
//
// Current is the site's configuration version (sp_sites.version), the number a
// history page marks as "in use". It is repeated here rather than left to the
// caller comparing Items, because the current version may be absent from the
// page: a `limit` smaller than the history, or a pending row that has not
// committed, must not make the client guess. It is the same number as
// Site.ConfigVersion and never the concurrency Version.
type SiteVersionList struct {
	Items   []SiteVersion `json:"items"`
	HasMore bool          `json:"has_more"`
	Current int           `json:"current"`
}

// SiteCertificate is the metadata of one site's certificate
// (sp_site_certificates). The private key is never here: it stays in
// state/certs/ and the file is the secret.
//
// Domains is the SAN list with the primary domain first; the two X.509 stamps
// mirror notBefore/notAfter so an expired certificate is visible without
// parsing the PEM. The ETag is "sitecert:<site>:<updated_at>" because
// updated_at is the only mutable fact (the single writer bumps it on every
// change), which is also why there is no version counter.
type SiteCertificate struct {
	SiteID            string     `json:"site_id"`
	PrimaryDomain     string     `json:"primary_domain"`
	Domains           []string   `json:"domains"`
	Status            string     `json:"status"`
	NotBefore         *time.Time `json:"not_before,omitempty"`
	NotAfter          *time.Time `json:"not_after,omitempty"`
	Serial            string     `json:"serial,omitempty"`
	FingerprintSHA256 string     `json:"fingerprint_sha256,omitempty"`
	LastError         string     `json:"last_error,omitempty"`
	IssuedAt          *time.Time `json:"issued_at,omitempty"`
	RenewedAt         *time.Time `json:"renewed_at,omitempty"`
	UpdatedAt         time.Time  `json:"updated_at"`
	ETag              string     `json:"etag"`
}

// SiteBackup is one row of a site's backup catalogue (sp_site_backups): the
// metadata of an archive under state/backups/<site>/<id>.*. The bytes are
// never in the DB and this endpoint never reads the file, so a backup whose
// archive is gone still appears with its recorded path.
//
// The four hashes cover four different facts (archive bytes, included conf,
// file tree manifest, site row snapshot) and none is redundant. State is the
// backup job's state (creating, ready, error, deleted); DeletedAt is a soft
// delete so the row outlives the archive.
//
// The ETag includes state and created_at, so a backup that moves from
// creating to ready invalidates a cached read: "sitebak:<id>:<state>:<created_at>".
type SiteBackup struct {
	ID           string     `json:"id"`
	SiteID       string     `json:"site_id"`
	State        string     `json:"state"`
	Path         string     `json:"path"`
	SizeBytes    int64      `json:"size_bytes"`
	SHA256       string     `json:"sha256"`
	ConfigSHA256 string     `json:"config_sha256"`
	FilesSHA256  string     `json:"files_sha256"`
	FilesCount   int        `json:"files_count"`
	DBIncluded   bool       `json:"db_included"`
	Message      string     `json:"message"`
	Actor        string     `json:"actor"`
	Tool         string     `json:"tool"`
	CreatedAt    time.Time  `json:"created_at"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
	DeletedAt    *time.Time `json:"deleted_at,omitempty"`
	ETag         string     `json:"etag"`
}

// SiteBackupList is the payload of GET /v1/sites/{id}/backups. Items is always
// an array and newest first; a soft-deleted backup is included because the row
// is the only record that it ever existed.
type SiteBackupList struct {
	Items   []SiteBackup `json:"items"`
	HasMore bool         `json:"has_more"`
}

// SiteBackupDeleteResult is the payload of
// DELETE /v1/sites/{id}/backups/{backup_id} (P3c). Removed is true once the row
// is retired.
//
// There is deliberately no file list: the archive under state/backups is
// removed on a best-effort basis after the row, and a leftover file the agent
// could not unlink is logged rather than reported, so a client must not read
// this answer as a proof that every byte is gone. The row is the catalogue
// entry, and this answer says that entry is no longer live.
type SiteBackupDeleteResult struct {
	Removed bool `json:"removed"`
}

// SiteBackupClone is the body of POST
// /v1/sites/{id}/backups/{backup_id}/clone (P3c). It creates a new site from
// one backup of an existing site: ID is required and must not name the source
// or another live site. Name, Domains and Root are optional overrides; a
// missing name/domains keep the snapshot's value, and a missing root becomes
// the usual <web_root>/<id> default so a clone never shares the source's tree.
type SiteBackupClone struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Domains []string `json:"domains,omitempty"`
	Root    string   `json:"root,omitempty"`
}

// SiteBackupRestore is the body of POST
// /v1/sites/{id}/backups/{backup_id}/restore (P3c). The route is destructive
// (§4.7): Confirm must equal the backup id in the path, and the agent derives
// the expected value from the route rather than trusting this field. The body is
// required for exactly that reason; there is no precondition here, because the
// parent site's version is not the validator of a backup.
type SiteBackupRestore struct {
	Confirm string `json:"confirm"`
}

// SiteTrash is one row of the site recovery shelf (sp_site_trash): the site
// row and configuration as they were at delete time, kept so a mis-click can be
// undone within 30 days. /www is never touched by a delete, so the payload is
// metadata only.
//
// SiteJSON and Conf are the stored TEXT snapshots, not re-decoded objects: a
// snapshot written by an older agent must stay readable even when this build no
// longer understands its fields, and embedding it as JSON would also turn a
// malformed snapshot into an encoder failure on every list call.
//
// The ETag uses the configuration version captured at delete time —
// "trash:<id>:<version>" (§3.1.3) — because a restore is conditioned on the
// trash row, not on the deleted site.
type SiteTrash struct {
	ID         string     `json:"id"`
	SiteID     string     `json:"site_id"`
	SiteJSON   string     `json:"site_json"`
	Conf       string     `json:"conf"`
	SHA256     string     `json:"sha256"`
	Version    int        `json:"version"`
	DeletedAt  time.Time  `json:"deleted_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RestoredAt *time.Time `json:"restored_at,omitempty"`
	Actor      string     `json:"actor,omitempty"`
	Tool       string     `json:"tool,omitempty"`
	Note       string     `json:"note,omitempty"`
	ETag       string     `json:"etag"`
}

// SiteTrashList is the payload of GET /v1/sites/trash. Items is always an array
// and newest-deleted first; a restored row stays listed with restored_at set
// until the sweeper removes it.
type SiteTrashList struct {
	Items   []SiteTrash `json:"items"`
	HasMore bool        `json:"has_more"`
}

// SiteDelete is the body of DELETE /v1/sites/{id} and of
// DELETE /v1/sites/trash/{trash_id}. Both routes are destructive (§4.7), so the
// body must repeat the id the path targets: the site id for the first, the
// trash id for the second. The agent derives the expected value from the route,
// so a body that confirms something else is a 422, never a redirect.
//
// ExpectedVersion is the §7.2 alternative to If-Match on the site delete. It is
// absent on a trash purge: the site row is already gone, and the trash row has
// no concurrency version of its own to compare.
type SiteDelete struct {
	Confirm         string `json:"confirm"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
}

// SiteDeleteResult is the payload of a successful DELETE /v1/sites/{id}: the
// site row is gone, and this is the handle on the configuration that replaced
// it. ExpiresAt is the end of the 30-day window measured from the deletion, and
// ETag is the trash row's validator ("trash:<id>:<version>", §3.1.3) so a later
// restore or purge can be conditioned on the entry the caller was given.
type SiteDeleteResult struct {
	TrashID   string    `json:"trash_id"`
	SiteID    string    `json:"site_id"`
	ExpiresAt time.Time `json:"expires_at"`
	ETag      string    `json:"etag"`
}

// SiteTrashPurgeResult is the payload of DELETE /v1/sites/trash/{trash_id}.
// Removed is 1 for a single-entry purge; the field exists so the shape matches
// the file trash purge and a future "clear the shelf" endpoint can report N.
type SiteTrashPurgeResult struct {
	Purged  bool `json:"purged"`
	Removed int  `json:"removed"`
}

// SiteCertificateDeleteResult is the payload of
// DELETE /v1/sites/{id}/certificates (P3c). Removed is true once the metadata
// row is gone.
//
// There is deliberately no file list: the certificate and the private key under
// state/certs/ are never touched by this endpoint, so a client that asked for
// the row to be forgotten must not read this answer as "the key was destroyed".
// SiteID is absent because the path already names the site and the route cannot
// answer for another one.
type SiteCertificateDeleteResult struct {
	Removed bool `json:"removed"`
}

// SiteRestore is the body of POST
// /v1/sites/{id}/versions/{version}/restore (P3b-5). The path names the site and
// the version; the body may only carry §7.2's expected_version alternative to
// If-Match, because the target version is not the concurrency version and can
// never be the validator of the parent site.
//
// The body is optional: a client that sends If-Match alone restores without one,
// and an absent expected_version keeps the 428/If-Match path intact.
type SiteRestore struct {
	ExpectedVersion *int `json:"expected_version,omitempty"`
}
