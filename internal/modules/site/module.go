// Package site is the 网站 module (M3 S1): a site is a row, and nginx is told
// about it through one file per site.
//
// The split is the point. The panel validates, renders and remembers; the
// agent (root) writes the file, proves it with `nginx -t`, reloads, and puts
// the old file back when either step fails. The panel has no write access to
// /etc/nginx and no business having one.
//
// S1 is static sites on port 80: no PHP, no proxy, no TLS, and no taking over
// the host's nginx. The only file this feature puts under /etc/nginx is the
// include pointer, and the agent refuses to replace one it did not write.
package site

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"saopanel/internal/core/registry"
	"saopanel/internal/core/rt"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

// Name is the module id. Tool names must be prefixed with it.
const Name = "site"

// Failure codes this module adds to the model's own.
const (
	// CodeNoStore is "this panel was built without a site table".
	CodeNoStore = "store_unavailable"
	// CodeNoAgent is "no node is connected, so nothing can reach nginx".
	CodeNoAgent = "node_offline"
)

// Store is the part of the site table this module uses.
//
// It is an interface for the same reason the app store's is: the rules worth
// testing - "apply first, persist second", "a taken domain is refused", "the
// root survives a delete" - must be testable without a database, and the first
// draft of this module had them inverted in a way only a test would catch.
//
// It holds the five methods S1 needed and nothing more. The version history
// and the trash have their own interfaces, so a test of the site's own rules
// is not forced to implement a version table it never touches.
type Store interface {
	Save(ctx context.Context, v sitemodel.Site) (sitemodel.Site, error)
	Get(ctx context.Context, id string) (sitemodel.Site, error)
	List(ctx context.Context) ([]sitemodel.Site, error)
	Delete(ctx context.Context, id string) error
	DomainOwner(ctx context.Context, domain, exceptID string) (string, error)
}

// VersionStore is the version history: what a change wrote, and whether it
// took effect.
//
// It is separate from Store because the two answer different questions, and
// because the list is expected to grow: T4 adds the methods that serve the
// version list and the restore, and the interface grows with it rather than
// the site table's.
type VersionStore interface {
	// CreatePending records a change that is about to be made.
	CreatePending(ctx context.Context, v sitemodel.Version) (sitemodel.Version, error)
	// CommitVersion makes a pending version the current one.
	CommitVersion(ctx context.Context, siteID string, version int) (sitemodel.Site, error)
	// RollbackVersion undoes a pending version.
	RollbackVersion(ctx context.Context, siteID string, version int) error
	// MarkVersionFailed records that the outcome could not be decided.
	MarkVersionFailed(ctx context.Context, siteID string, version int, note string) error
	// GetVersion reads one version, with its configuration.
	GetVersion(ctx context.Context, siteID string, version int) (sitemodel.Version, error)
	// ListVersions reads the history without the configuration payloads.
	ListVersions(ctx context.Context, siteID string) ([]sitemodel.VersionMeta, error)
	// CurrentVersion reads the version the site is serving.
	CurrentVersion(ctx context.Context, siteID string) (sitemodel.Version, error)
	// ListPending returns the changes that were started and never finished,
	// across every site. It is what the crash-recovery routine asks for.
	ListPending(ctx context.Context) ([]sitemodel.Version, error)
	// PruneVersions drops the versions past the retention limit.
	PruneVersions(ctx context.Context, siteID string) error
}

// TrashStore is the recycle bin: a deleted site, kept long enough to be
// taken back.
//
// Like the version history it is its own interface, and it is deliberately
// small: the methods that list and restore come with T4, when there is
// something to list and restore for.
//
// The two methods that are here now are the crash-recovery ones. A delete
// that was interrupted leaves an entry behind, and the panel has to be able
// to find it and to record that it could not be settled.
type TrashStore interface {
	// InsertTrash records a deleted site.
	InsertTrash(ctx context.Context, t sitemodel.Trash) error
	// GetTrash reads one trashed site, with its configuration.
	GetTrash(ctx context.Context, id string) (sitemodel.Trash, error)
	// ListTrash reads the entries without their configuration payloads.
	ListTrash(ctx context.Context) ([]sitemodel.TrashMeta, error)
	// RestoreTrash marks an entry as taken back out.
	RestoreTrash(ctx context.Context, id string) (sitemodel.Trash, error)
	// PurgeTrash removes the entries past their expiry.
	PurgeTrash(ctx context.Context, before time.Time) ([]sitemodel.Trash, error)
	// DeleteTrash removes a trashed site for good.
	DeleteTrash(ctx context.Context, id string) error
	// ListUnrestoredTrash returns the entries that were deleted and never
	// taken back out. It is what the crash-recovery routine asks for.
	ListUnrestoredTrash(ctx context.Context) ([]sitemodel.Trash, error)
	// MarkTrashFailed records that an entry could not be settled.
	MarkTrashFailed(ctx context.Context, id, note string) error
}

// Archiver retires a site: it marks the version that was serving as trashed,
// and removes the row.
//
// It is one method because it is one transaction. The version and the row are
// two tables, and a delete that removed the row and then failed to mark the
// version would leave a site with no row and a version that claims to be
// current.
//
// The trash entry is not written here: the caller writes it before the
// configuration is archived, so that a crash in between leaves something to
// reconcile. This method only commits the two writes that have to happen
// together, and it checks that the entry it was told about is really there.
//
// This is the one place the design's three narrow interfaces did not cover:
// the version history has no "mark this one trashed" and the trash has no
// "remove the site's row", and neither should grow one just to serve a
// delete that has to be atomic.
type Archiver interface {
	ArchiveSite(ctx context.Context, siteID, trashID string) error
}

// The production store is one value behind both narrow interfaces. These
// assertions keep the next signature change from drifting them apart.
var (
	_ VersionStore = (*sitemodel.Store)(nil)
	_ TrashStore   = (*sitemodel.Store)(nil)
)

// Deps wires the module. Zero value is legal: `saopanel module list` never
// serves a request, so the list is empty and every write refuses instead of
// panicking.
type Deps struct {
	Store Store
	// Versions is the version history. In production it is the same store as
	// the site table; in a test it can be a fake that only answers the
	// version questions.
	Versions VersionStore
	// Trash is the recycle bin, and Archiver retires a site. In production
	// they are the same store as well.
	Trash    TrashStore
	Archiver Archiver
	// Certificates is the certificate metadata. Nil means the SSL surface is
	// unavailable rather than silently pretending there is no certificate.
	Certificates CertificateStore
	// Backups is the local backup catalog. BackupDir is the data directory
	// under which archives live; BackupKeep is the per-site retention count.
	Backups    BackupStore
	BackupDir  string
	BackupKeep int
	// Node is the node the backups belong to. Only "local" is served: a remote
	// provider is explicitly unsupported in S5 rather than silently approximate.
	Node string
	// ConfDir is where the agent keeps site files. The panel only needs it to
	// recognise its own blocks in `nginx -T`.
	ConfDir string
	// AppsRoot is where the app store unpacks packages. A Web App payload is
	// copied from here by the agent.
	AppsRoot string
	// WebAppRoot is where Web App state, htpasswd files and secrets live.
	WebAppRoot string
	// WebRoot is the tree a new root defaults to, and the one the model
	// accepts alongside /var/www.
	WebRoot string
	// LogDir is rendered into each site file; the agent creates it. Empty
	// means sitemodel.DefaultLogDir, which is also the agent's default.
	LogDir string
	// HTTPPort and TLSPort are the deployment's listeners. Production uses
	// 80/443; an isolated test panel injects 5002/8443. They are not stored
	// in the site row.
	HTTPPort int
	TLSPort  int
	// AcmeRoot is where HTTP-01 challenge files are written, and CertDir is
	// where issued certificates live. Both are rendered into v2 site files.
	AcmeRoot string
	CertDir  string
	// AcmeEmail and AcmeDirectory are the certificate authority settings.
	// Email is required before issuing; Directory defaults to Let's Encrypt
	// production when empty.
	AcmeEmail     string
	AcmeDirectory string
	// Client probes a site. Nil means a 3-second client that does not follow
	// redirects.
	Client *http.Client
	Logger *slog.Logger
}

// Caller is the panel → node door. *nodehub.Hub implements it; the interface
// exists so the module's rules are testable without a socket.
type Caller interface {
	Call(ctx context.Context, name string, args json.RawMessage) (string, json.RawMessage, error)
}

// Module implements registry.Module.
type Module struct {
	deps Deps
	mu   sync.RWMutex
	call Caller
	// siteLocks holds one lock per site, so two changes to the same site
	// cannot overlap. The map is created on first use and never shrinks: a
	// panel has a bounded number of sites, and a lock that is removed while
	// somebody holds it would let a second change through.
	siteLocks sync.Map
	// trashSeq counts the deletions this process has made. It is part of the
	// trash entry's id, because two deletions of the same site must not
	// produce the same id - the trash table's primary key would refuse the
	// second one.
	trashSeq atomic.Uint64
	// jobs is attached after the queue exists, like the app store's queue.
	jobs *jobs.Service
}

// New builds the module.
func New(d Deps) *Module {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.ConfDir == "" {
		d.ConfDir = DefaultConfDir
	}
	if d.WebRoot == "" {
		d.WebRoot = sitemodel.DefaultWebRoot
	}
	if d.AcmeRoot == "" {
		d.AcmeRoot = "/var/lib/saopanel/acme"
	}
	if d.CertDir == "" {
		d.CertDir = "/var/lib/saopanel/certs"
	}
	if d.WebAppRoot == "" {
		d.WebAppRoot = "/var/lib/saopanel/webapps"
	}
	if d.Client == nil {
		d.Client = probeClient()
	}
	return &Module{deps: d}
}

// SetAgent attaches the node link. The hub is built after the modules, so this
// is the second half of the wiring, the same way the app store gets its queue.
func (m *Module) SetAgent(c Caller) {
	m.mu.Lock()
	m.call = c
	m.mu.Unlock()
}

// caller returns the node link, or a coded error when there is none.
func (m *Module) caller() (Caller, error) {
	m.mu.RLock()
	c := m.call
	m.mu.RUnlock()
	if c == nil {
		return nil, &sitemodel.Error{CodeName: CodeNoAgent, Msg: "this panel has no node link"}
	}
	return c, nil
}

func (*Module) Name() string { return Name }

func (*Module) Meta() registry.Meta {
	return registry.Meta{Title: "网站", Icon: "globe", Order: 110, Group: "站点"}
}

// Depends keeps the declared edge to the web server module: a site without an
// nginx is a row that renders nothing.
func (*Module) Depends() []string { return []string{"web-server"} }

func (*Module) Register(*registry.Registry) error { return nil }

// Start runs the reconciler and the recycle-bin sweep.
//
// It is a loop and not a single pass because the node is very often not
// connected when the panel starts: the agent connects when it comes up, and a
// panel that asked its question once, too early, would leave the pending
// version pending until the next restart. So the question is asked again and
// again, and it costs one indexed query when there is nothing pending.
//
// The reconciler takes the same per-site lock a change takes, so it never
// runs in the middle of one.
func (m *Module) Start(ctx context.Context) error {
	if m.deps.Versions != nil {
		rt.Go("site.reconcile", func(ctx context.Context) {
			m.reconcileLoop(ctx)
		})
	}
	if m.deps.Trash != nil {
		rt.Go("site.trash.cleanup", func(ctx context.Context) {
			m.trashCleanupLoop(ctx)
		})
	}
	m.startCertRenewal(ctx)
	return nil
}

// reconcileLoop asks about pending changes until the panel stops.
func (m *Module) reconcileLoop(ctx context.Context) {
	ticker := time.NewTicker(reconcileEvery)
	defer ticker.Stop()
	for {
		m.reconcilePending(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// reconcileEvery is how often the pending list is looked at.
//
// A minute is short enough that a node which comes back is picked up while
// somebody is still watching, and long enough that a panel with nothing
// pending asks one indexed query a minute.
const reconcileEvery = time.Minute

// reconcilePending runs one reconciliation pass and logs what it did.
func (m *Module) reconcilePending(ctx context.Context) {
	results, err := m.ReconcileSiteVersions(ctx)
	if err != nil {
		m.log().Warn("site.reconcile.error", "err", err)
	} else {
		for _, r := range results {
			m.log().Info("site.reconcile.result", "id", r.SiteID, "version", r.Version,
				"outcome", r.Outcome, "msg", r.Msg)
		}
	}
	// The deletes that were interrupted are settled in the same pass: they
	// are the other half of the same transaction, and a panel that came back
	// from a crash has to settle both.
	trashResults, err := m.ReconcileSiteTrash(ctx)
	if err != nil {
		m.log().Warn("site.reconcile.trash_error", "err", err)
		return
	}
	for _, r := range trashResults {
		m.log().Info("site.reconcile.trash_result", "id", r.SiteID, "trash", r.TrashID,
			"outcome", r.Outcome, "msg", r.Msg)
	}
}

func (*Module) Stop(context.Context) error { return nil }

func (*Module) Routes() []registry.Route {
	return []registry.Route{{Path: "/site", Title: "网站", Kind: registry.RouteBuiltin, Component: "site"}}
}

// HTTP serves the site endpoints. The registry mounts them under /api/site/.
func (m *Module) HTTP() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sites", m.handleList)
	mux.HandleFunc("POST /sites", m.handleSave)
	mux.HandleFunc("PUT /sites/{id}", m.handleSave)
	mux.HandleFunc("DELETE /sites/{id}", m.handleDelete)
	mux.HandleFunc("POST /sites/{id}/probe", m.handleProbe)
	mux.HandleFunc("GET /sites/{id}/versions", m.handleVersions)
	mux.HandleFunc("GET /sites/{id}/versions/{version}", m.handleVersion)
	mux.HandleFunc("POST /sites/{id}/restore", m.handleVersionRestore)
	mux.HandleFunc("GET /sites/{id}/cert", m.handleCertStatus)
	mux.HandleFunc("POST /sites/{id}/cert/issue", m.handleCertIssue)
	mux.HandleFunc("POST /sites/{id}/cert/renew", m.handleCertRenew)
	mux.HandleFunc("PUT /sites/{id}/cert/settings", m.handleCertSettings)
	mux.HandleFunc("GET /trash", m.handleTrashList)
	mux.HandleFunc("POST /trash/{id}/restore", m.handleTrashRestore)
	mux.HandleFunc("DELETE /trash/{id}", m.handleTrashDelete)
	mux.HandleFunc("GET /sites/{id}/backups", m.handleBackupList)
	mux.HandleFunc("POST /sites/{id}/backups", m.handleBackupCreate)
	mux.HandleFunc("POST /backups/{id}/restore", m.handleBackupRestore)
	mux.HandleFunc("POST /backups/{id}/clone", m.handleBackupClone)
	mux.HandleFunc("DELETE /backups/{id}", m.handleBackupDelete)
	mux.HandleFunc("POST /preview", m.handlePreview)
	return mux
}

// Resources declares nothing: the panel writes its own table and speaks to the
// agent. The root directory and /etc/nginx are the agent's, and it has its own
// allowlist.
func (*Module) Resources() tool.Resources { return tool.Resources{} }

// store is the zero-store answer: a panel built without a table refuses every
// call instead of panicking on a nil dereference.
func (m *Module) store() (Store, error) {
	if m.deps.Store == nil {
		return nil, errors.New(CodeNoStore + ": this panel has no site table")
	}
	return m.deps.Store, nil
}
