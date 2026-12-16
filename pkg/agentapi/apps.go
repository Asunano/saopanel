package agentapi

import "time"

// DomainAppstore is the installed-application domain in Capabilities.Domains.
// It lives here, with the app DTOs, because the domain lands together with the
// endpoints: types.go names the first three domains and every later one is
// added with its payload types instead of in a central list.
const DomainAppstore = "appstore"

// App is one installed application as the node ledger
// (sp_appstore_installed) holds it: the payload of GET /v1/apps/{id} and one
// item of GET /v1/apps. It is a projection of the row plus that row's ETag; the
// read never inspects the version directory, so an app whose files were
// removed behind the agent's back still appears with the state the last writer
// recorded.
//
// Two version numbers, two meanings (agent-api §7.6):
//   - Version is the concurrency version, the resource_version column. It is
//     the number in ETag and the one a write precondition compares.
//   - AppVersion is the application version, the existing version column. It
//     moves on an upgrade, not on a start/stop.
//
// Build and VersionDir are the installer's record of what it wrote, carried so
// the panel can show which build is on disk; VersionDir is display metadata,
// not a path a client can ask this API to read. State is the stored lifecycle
// name (installing, running, stopped, not_installed, removing) and stays a
// string, so a client renders a state a newer agent added instead of failing to
// decode the response. Capabilities is the manifest's capability names and is
// always an array, never null.
type App struct {
	ID           string    `json:"id"`
	AppVersion   string    `json:"app_version"`
	Version      int       `json:"version"`
	ETag         string    `json:"etag"`
	Build        string    `json:"build"`
	VersionDir   string    `json:"version_dir"`
	State        string    `json:"state"`
	Unit         string    `json:"unit"`
	Capabilities []string  `json:"capabilities"`
	Message      string    `json:"message"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// AppList is the payload of GET /v1/apps. Items is always an array (never
// null) and sorted by id, the stable key two node snapshots can be merged by.
// The ledger is small enough to read whole, so there is no cursor: HasMore is
// always false today, and a client refetches rather than continues.
type AppList struct {
	Items   []App `json:"items"`
	HasMore bool  `json:"has_more"`
}

// AppIndexStatus is the payload of GET /v1/apps/index: the catalogue the node
// would install from, as the signed source last verified it (§9.3). It is
// display state, not an operation — the read never refreshes, so a panel may
// poll it without triggering a download.
//
// Mode is one of:
//   - "local": the packaged manifests bundled with the agent (the default, and
//     the mode whenever no signed source is configured);
//   - "signed": a verified cached generation from the signed source;
//   - "unconfigured": no usable source, or no index manager wired into this
//     agent build. Configured then says the same thing as a bool.
//
// Source is the configured index URL, or "local" in packaged mode. GeneratedAt
// is the index document's own timestamp and LastRefreshAt is when this node
// verified it; both are RFC 3339 strings and empty when nothing was verified.
// ManifestCount is the number of apps in the active generation (0 in local
// mode), and Cached reports whether a verified signed generation is active.
// LastError/LastErrorCode explain the most recent failure in prose and in the
// stable index codes (appstore_index_*); the code is omitted when there is no
// error.
type AppIndexStatus struct {
	Configured    bool   `json:"configured"`
	Mode          string `json:"mode"`
	Source        string `json:"source"`
	GeneratedAt   string `json:"generated_at"`
	LastRefreshAt string `json:"last_refresh_at"`
	LastError     string `json:"last_error"`
	LastErrorCode string `json:"last_error_code,omitempty"`
	ManifestCount int    `json:"manifest_count"`
	Cached        bool   `json:"cached"`
}

// AppAction is the payload of POST /v1/apps/{id}/{action}: the node job that
// will perform install, upgrade, start, stop, reload or uninstall.
//
// An action is a long task — an install downloads a version directory and
// rewrites a unit — so the request only queues it and answers 202. Status is
// the job's state at creation (queued today); the client follows Location
// (/v1/jobs/{job_id}) for progress and logs, and the app's new state arrives
// through GET /v1/apps/{id} once the job succeeds. The action word is not
// echoed: the request already named it.
type AppAction struct {
	JobID  string `json:"job_id"`
	Status string `json:"status"`
}

// AppCatalogEntry is one installable application as the node's manifest
// directory describes it: the payload of one item of GET /v1/apps/catalog and
// the catalogue half the panel merges with the installed ledger.
//
// It deliberately carries no installation state. The ledger is the source of
// truth for what is installed, running or being removed; a catalogue entry
// says what could be installed next. A caller that treated an entry as an
// installation would offer a start button for an app with no files on disk.
//
// Version is the manifest's application version, not the ledger's
// resource_version. Kind is the install shape (empty for the historical
// systemd service, "files" for a static tree) and Runtime is the normalised
// process model (systemd, docker or files). Ports and Requires are what the
// panel shows before an install, and Capabilities is what the app provides:
// the panel uses it to warn about mutually exclusive providers (nginx and
// OpenResty both provide web-server) before attempting an install. SHA256 is
// the flat artefact checksum and is empty for a docker manifest (which installs
// no tarball). Manifest is the file's base name under the manifest directory,
// never an absolute path.
type AppCatalogEntry struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Version      string   `json:"version"`
	Summary      string   `json:"summary"`
	Kind         string   `json:"kind"`
	Runtime      string   `json:"runtime"`
	Ports        []int    `json:"ports"`
	Requires     []string `json:"requires"`
	Capabilities []string `json:"capabilities"`
	SHA256       string   `json:"sha256"`
	Manifest     string   `json:"manifest"`
}

// AppCatalogList is the payload of GET /v1/apps/catalog. Items is always an
// array (never null) and sorted by id, so the catalogue and the ledger can be
// merged by the same stable key. The catalogue is small enough to read whole;
// a missing or empty manifest directory is an empty list, not an error.
type AppCatalogList struct {
	Items []AppCatalogEntry `json:"items"`
}
