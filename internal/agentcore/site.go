package agentcore

// The site surface (M3 S1): read nginx's own view, write one site file, prove
// it with `nginx -t`, reload, and put the old file back when either step fails.
//
// What this file deliberately does not do:
//   - it does not claim nginx's unit or replace /etc/nginx/nginx.conf;
//   - it writes exactly one include file, paths.NginxInclude(); the host's
//     /etc/nginx/conf.d/saopanel.conf is a symlink to it;
//   - it never deletes a web root, not even the one it created;
//   - it renders nothing: the panel owns the template.
//
// The agent runs the operations, because it is root and owns /etc/nginx, and
// because reload signals the master. The config *test*, however, runs as the
// account the instance serves under: nginx opens its log files while testing and
// creates them owned by whoever ran the test, so a root-run `nginx -t` would
// leave logs the serving master cannot reopen. See asService in siteexec.go.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"saopanel/internal/paths"
	"saopanel/internal/site"
)

// SiteOptions is the config the agent was started with.
type SiteOptions struct {
	NginxBin    string
	ConfDir     string
	IncludePath string
	WebRoot     string
	LogDir      string
	// AppsRoot is where the app store installs packages. It is what makes the
	// difference between "a distro nginx on PATH" and "the nginx the panel
	// installed", and the two are not interchangeable: the store's nginx is
	// started with -c <dir>/conf/nginx.conf -p <dir>, so testing it with a bare
	// `nginx -t` would test a different configuration than the one serving.
	AppsRoot string
	// ServiceUser is the account the panel's own nginx runs as (its unit's
	// User=). Config tests drop to it, so the log files they create belong to
	// the account that has to reopen them.
	ServiceUser string
	// WebUser is the account that executes site code (PHP-FPM's user). Site
	// roots it owns are the ones site code may write, and the reason it is not
	// ServiceUser: a site sharing the panel's account can read the panel's
	// database and keys. install.sh creates it; a machine without the account
	// falls back to ServiceUser so a site still gets created.
	WebUser string
	// TrashDir is where a deleted site's configuration waits for its thirty
	// days. It is under the panel's state directory by default, because that
	// is the only tree the agent's unit grants for writing besides the web
	// roots it created.
	TrashDir string
	// CertDir and AcmeRoot are where certificates and HTTP-01 tokens are
	// written. They are defaults for the certificate surface; a request can
	// not point them at another tree.
	CertDir  string
	AcmeRoot string
}

// SiteManager performs the four site operations.
type SiteManager struct {
	opts SiteOptions
	log  *slog.Logger
	run  func(ctx context.Context, bin string, args []string, out io.Writer) error
	// fileMu serializes site-file mutations. 00-common.conf depends on the
	// whole directory, so two different sites cannot safely scan and rewrite
	// that state concurrently.
	fileMu sync.Mutex
	// lookupUser is user.Lookup, injectable so a test can decide whether the
	// service account exists on the machine running the test.
	lookupUser func(name string) (*user.User, error)
}

// The two accounts are names, not paths; every path default comes from
// internal/paths (see docs/design/path-model.md).
const (
	// defaultServiceUser is the account install.sh creates and the store's
	// units run as.
	defaultServiceUser = "saopanel"
	// defaultWebUser is the account install.sh creates for site code.
	defaultWebUser = "www-php"
	nginxTimeout   = 30 * time.Second
	maxNginxDump   = 8 << 20
	maxNginxOutput = 64 << 10
)

// NewSiteManager fills the defaults and returns the manager.
func NewSiteManager(o SiteOptions, lg *slog.Logger) *SiteManager {
	if lg == nil {
		lg = slog.Default()
	}
	if o.NginxBin == "" {
		o.NginxBin = "nginx"
	}
	if o.ConfDir == "" {
		o.ConfDir = paths.SiteConf()
	}
	if o.IncludePath == "" {
		// The file a host nginx includes. /etc/nginx/conf.d holds a symlink to
		// it; the agent never writes into the host's directory itself.
		o.IncludePath = paths.NginxInclude()
	}
	if o.WebRoot == "" {
		o.WebRoot = paths.WWW()
	}
	if o.LogDir == "" {
		o.LogDir = paths.SiteLogs()
	}
	if o.AppsRoot == "" {
		o.AppsRoot = paths.Apps()
	}
	if o.ServiceUser == "" {
		o.ServiceUser = defaultServiceUser
	}
	if o.WebUser == "" {
		o.WebUser = defaultWebUser
	}
	if o.TrashDir == "" {
		o.TrashDir = paths.SiteTrash()
	}
	if o.CertDir == "" {
		o.CertDir = paths.Certs()
	}
	if o.AcmeRoot == "" {
		o.AcmeRoot = paths.Acme()
	}
	return &SiteManager{opts: o, log: lg, run: runNginx, lookupUser: user.Lookup}
}

// Read returns `nginx -T`. A failing test is still a read: the panel needs the
// error to show why the dump is missing, not a fabricated empty list.
func (m *SiteManager) Read(ctx context.Context) SiteReadResult {
	t, err := m.nginx()
	if err != nil {
		return SiteReadResult{Code: "nginx_missing", Msg: err.Error()}
	}
	out, err := m.runTest(ctx, maxNginxDump, t, "-T")
	res := SiteReadResult{Dump: out, Bin: t.bin}
	if err != nil {
		res.Code, res.Msg = "nginx_test_failed", err.Error()
		return res
	}
	res.OK = true
	return res
}

// Prepare repairs what an older build left behind, before anything else runs.
//
// The site log directory has to belong to the account nginx serves under; a
// machine that ran an older build has root-owned files there, and the store's
// next install runs `nginx -t` over configs that name them *before* any site save
// could repair anything. Called once at agent start, where we are certainly root.
func (m *SiteManager) Prepare() error {
	return ensureLogDir(m.opts.LogDir)
}

// Apply writes the site file and makes nginx accept it.
func (m *SiteManager) Apply(ctx context.Context, req SiteApplyRequest) SiteApplyResult {
	if err := m.validate(req.ID, req.Root, req.Conf); err != nil {
		return SiteApplyResult{Code: "args_invalid", Msg: err.Error()}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	if err := m.ensureInclude(ctx); err != nil {
		var coded interface{ Code() string }
		if errors.As(err, &coded) {
			return SiteApplyResult{Code: coded.Code(), Msg: err.Error()}
		}
		return SiteApplyResult{Code: "include_failed", Msg: err.Error()}
	}
	// nginx opens access_log/error_log while testing the config, so both the
	// log directory and the root have to exist before -t runs.
	if err := ensureLogDir(m.opts.LogDir); err != nil {
		return SiteApplyResult{Code: "log_dir_failed", Msg: "create log dir: " + err.Error()}
	}
	// The site directory is ours to create: the installer does it, but a panel
	// that upgraded from a build without this feature has no such directory and
	// the write would fail with ENOENT three layers down.
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		return SiteApplyResult{Code: "write_failed", Msg: "create site-conf dir: " + err.Error()}
	}
	if req.Root != "" {
		if err := ensureRoot(req.Root, req.ID, m.webOwner()); err != nil {
			return SiteApplyResult{Code: "root_failed", Msg: err.Error()}
		}
	}
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(req.ID))
	backup, old, existed, err := m.snapshot(path, req.ID)
	if err != nil {
		return SiteApplyResult{Code: "snapshot_failed", Msg: err.Error()}
	}
	if err := writeAtomic(path, []byte(req.Conf), 0o644); err != nil {
		return SiteApplyResult{Code: "write_failed", Msg: err.Error()}
	}
	if err := m.syncProxyCommon(); err != nil {
		return m.rollbackApply(path, old, existed, backup, err)
	}
	res := m.verifyAndReload(ctx, path, old, existed, backup)
	res.ConfigPath = path
	res.Snapshot = backup
	// The digest of the file that is on disk now. The panel records it as the
	// version's identity, and it can only learn it from here: the file lives
	// on the node, and the node may be another machine.
	if res.OK {
		res.SHA256 = fileDigest(path)
	}
	return res
}

// Delete removes the site file; the web root stays where it is.
func (m *SiteManager) Delete(ctx context.Context, id string) SiteApplyResult {
	if !validSiteID(id) {
		return SiteApplyResult{Code: "args_invalid", Msg: "bad site id"}
	}
	m.fileMu.Lock()
	defer m.fileMu.Unlock()
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(id))
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// Already gone is the desired state. The model delete that follows is
		// idempotent too.
		if err := m.syncProxyCommon(); err != nil {
			return SiteApplyResult{Code: "write_failed", Msg: "sync " + proxyCommonFile + ": " + err.Error()}
		}
		return SiteApplyResult{OK: true, ConfigPath: path}
	}
	if err != nil {
		return SiteApplyResult{Code: "read_failed", Msg: err.Error()}
	}
	backup, _, existed, err := m.snapshot(path, id)
	if err != nil {
		return SiteApplyResult{Code: "snapshot_failed", Msg: err.Error()}
	}
	if err := os.Remove(path); err != nil {
		return SiteApplyResult{Code: "delete_failed", Msg: err.Error()}
	}
	if err := m.syncProxyCommon(); err != nil {
		return m.rollbackApply(path, old, existed, backup, err)
	}
	res := m.verifyAndReload(ctx, path, old, existed, backup)
	res.ConfigPath = path
	return res
}

// verifyOutcome is what came out of testing and reloading a configuration.
//
// It is deliberately not one of the wire shapes: apply, delete and archive
// all run the same two steps and then report in their own vocabulary, so the
// shared part is kept here and translated at the edge.
type verifyOutcome struct {
	OK       bool
	Code     string
	Msg      string
	Restored bool
	Output   string
}

// verifyAndReload runs -t, reloads, and restores the previous file when either
// step fails. On restore it runs -t again and reloads so the old site keeps
// serving.
func (m *SiteManager) verifyAndReload(ctx context.Context, path string, old []byte, existed bool, backup string) SiteApplyResult {
	out := m.verifyOutcome(ctx, path, old, existed)
	return SiteApplyResult{OK: out.OK, Code: out.Code, Msg: out.Msg, Backup: backup,
		Restored: out.Restored, Output: out.Output}
}

// verifyOutcome runs -t and reloads, restoring the previous file when either
// step fails.
//
// The restore is proven, not assumed: a restored file that no longer parses is
// worse than the failure we started with, so it is tested again and the
// answer says so.
func (m *SiteManager) verifyOutcome(ctx context.Context, path string, old []byte, existed bool) verifyOutcome {
	t, err := m.nginx()
	if err != nil {
		restored := m.restore(path, old, existed)
		m.syncProxyCommonAfterRollback()
		return verifyOutcome{Code: "nginx_missing", Msg: err.Error(), Restored: restored}
	}
	out, err := m.runTest(ctx, maxNginxOutput, t, "-t")
	if err != nil {
		restored := m.restore(path, old, existed)
		m.syncProxyCommonAfterRollback()
		if restored {
			if _, e := m.runTest(ctx, maxNginxOutput, t, "-t"); e != nil {
				return verifyOutcome{Code: "rollback_invalid", Msg: err.Error() + "; restored file also fails -t: " + e.Error(), Restored: true, Output: out}
			}
		}
		return verifyOutcome{Code: "nginx_test_failed", Msg: err.Error(), Restored: restored, Output: out}
	}
	out2, err := m.runCapped(ctx, t, "-s", "reload")
	if err != nil {
		restored := m.restore(path, old, existed)
		m.syncProxyCommonAfterRollback()
		if restored {
			_, _ = m.runCapped(ctx, t, "-s", "reload")
		}
		return verifyOutcome{Code: "nginx_reload_failed", Msg: err.Error(), Restored: restored,
			Output: strings.TrimSpace(out + "\n" + out2)}
	}
	return verifyOutcome{OK: true, Output: out}
}

// snapshot copies the current file into .backup and prunes old copies. A
// missing file is a valid snapshot: the rollback for a create is a delete.
func (m *SiteManager) snapshot(path, id string) (backup string, old []byte, existed bool, err error) {
	old, err = os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	dir := filepath.Join(m.opts.ConfDir, ".backup")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, false, err
	}
	backup = filepath.Join(dir, fmt.Sprintf("%s.%d.bak", id, time.Now().UnixNano()))
	if err := writeAtomic(backup, old, 0o600); err != nil {
		return "", nil, false, err
	}
	pruneBackups(dir, id, 20)
	return backup, old, true, nil
}

func pruneBackups(dir, id string, keep int) {
	matches, _ := filepath.Glob(filepath.Join(dir, id+".*.bak"))
	if len(matches) <= keep {
		return
	}
	sort.Strings(matches)
	for _, f := range matches[:len(matches)-keep] {
		_ = os.Remove(f)
	}
}

func (m *SiteManager) restore(path string, old []byte, existed bool) bool {
	if existed {
		if err := writeAtomic(path, old, 0o644); err != nil {
			m.log.Error("site.rollback", "path", path, "err", err)
			return false
		}
		return true
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		m.log.Error("site.rollback.remove", "path", path, "err", err)
		return false
	}
	return true
}

func (m *SiteManager) validate(id, root, conf string) error {
	if !site.ValidSiteID(id) {
		return errors.New("id must be a lowercase domain or name (letters, digits, dots or hyphens, max 253)")
	}
	if strings.TrimSpace(conf) == "" {
		return errors.New("conf is empty")
	}
	if len(conf) > 256<<10 {
		return errors.New("conf is larger than 256 KiB")
	}
	if root != "" {
		clean := filepath.Clean(root)
		if !filepath.IsAbs(clean) || clean != root {
			return fmt.Errorf("root %q is not a clean absolute path", root)
		}
		base := strings.TrimSuffix(m.opts.WebRoot, "/")
		if clean != base && !strings.HasPrefix(clean, base+"/") {
			return fmt.Errorf("root %q is outside %s", root, base)
		}
	}
	return nil
}

// validSiteID keeps the manager's local name for the shared model rule: a site
// id is its domain (www.example.com / 106.52.84.51) or a custom hostname-like
// name, up to 253 characters; dots are part of the id, never path separators.
func validSiteID(id string) bool { return site.ValidSiteID(id) }
