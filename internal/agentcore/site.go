package agentcore

// The site surface (M3 S1): read nginx's own view, write one site file, prove
// it with `nginx -t`, reload, and put the old file back when either step fails.
//
// What this file deliberately does not do:
//   - it does not claim nginx's unit or replace /etc/nginx/nginx.conf;
//   - it writes exactly one file under /etc/nginx: the include pointer;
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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"saopanel/internal/site"
	"saopanel/pkg/protocol"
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
}

// SiteManager performs the four site operations.
type SiteManager struct {
	opts SiteOptions
	log  *slog.Logger
	run  func(ctx context.Context, bin string, args []string, out io.Writer) error
	// lookupUser is user.Lookup, injectable so a test can decide whether the
	// service account exists on the machine running the test.
	lookupUser func(name string) (*user.User, error)
}

// Defaults are the documented install paths.
const (
	defaultSiteConfDir = "/var/lib/saopanel/site-conf"
	defaultIncludePath = "/etc/nginx/conf.d/saopanel.conf"
	defaultSiteWebRoot = "/www"
	defaultAppsRoot    = "/var/lib/saopanel/apps"
	// defaultServiceUser is the account install.sh creates and the store's
	// units run as.
	defaultServiceUser = "saopanel"
	nginxTimeout       = 30 * time.Second
	maxNginxDump       = 8 << 20
	maxNginxOutput     = 64 << 10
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
		o.ConfDir = defaultSiteConfDir
	}
	if o.IncludePath == "" {
		o.IncludePath = defaultIncludePath
	}
	if o.WebRoot == "" {
		o.WebRoot = defaultSiteWebRoot
	}
	if o.LogDir == "" {
		o.LogDir = site.DefaultLogDir
	}
	if o.AppsRoot == "" {
		o.AppsRoot = defaultAppsRoot
	}
	if o.ServiceUser == "" {
		o.ServiceUser = defaultServiceUser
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
		if err := ensureRoot(req.Root, req.ID); err != nil {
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
	res := m.verifyAndReload(ctx, path, old, existed, backup)
	res.ConfigPath = path
	return res
}

// Delete removes the site file; the web root stays where it is.
func (m *SiteManager) Delete(ctx context.Context, id string) SiteApplyResult {
	if !validSiteID(id) {
		return SiteApplyResult{Code: "args_invalid", Msg: "bad site id"}
	}
	path := filepath.Join(m.opts.ConfDir, site.ConfigFileName(id))
	old, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		// Already gone is the desired state. The model delete that follows is
		// idempotent too.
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
	res := m.verifyAndReload(ctx, path, old, existed, backup)
	res.ConfigPath = path
	return res
}

// verifyAndReload runs -t, reloads, and restores the previous file when either
// step fails. On restore it runs -t again and reloads so the old site keeps
// serving.
func (m *SiteManager) verifyAndReload(ctx context.Context, path string, old []byte, existed bool, backup string) SiteApplyResult {
	t, err := m.nginx()
	if err != nil {
		m.restore(path, old, existed)
		return SiteApplyResult{Code: "nginx_missing", Msg: err.Error(), Backup: backup}
	}
	out, err := m.runTest(ctx, maxNginxOutput, t, "-t")
	if err != nil {
		restored := m.restore(path, old, existed)
		// Prove the rollback: a restored file that no longer parses is worse
		// than the failure we started with.
		if restored {
			if _, e := m.runTest(ctx, maxNginxOutput, t, "-t"); e != nil {
				return SiteApplyResult{Code: "rollback_invalid", Msg: err.Error() + "; restored file also fails -t: " + e.Error(), Backup: backup, Restored: true, Output: out}
			}
		}
		return SiteApplyResult{Code: "nginx_test_failed", Msg: err.Error(), Backup: backup, Restored: restored, Output: out}
	}
	out2, err := m.runCapped(ctx, t, "-s", "reload")
	if err != nil {
		restored := m.restore(path, old, existed)
		if restored {
			_, _ = m.runCapped(ctx, t, "-s", "reload")
		}
		return SiteApplyResult{Code: "nginx_reload_failed", Msg: err.Error(), Backup: backup, Restored: restored,
			Output: strings.TrimSpace(out + "\n" + out2)}
	}
	return SiteApplyResult{OK: true, Backup: backup, Output: out}
}

// ensureInclude writes the one include pointer, and refuses to replace a file
// that is not ours.
//
// It is only needed for a distro nginx reading /etc/nginx/nginx.conf. The panel's
// own nginx includes the site directory from the config it was built with, and on
// a machine that never had a distro nginx there is no /etc/nginx at all — trying
// to create it is what made every site apply fail on a clean Debian with
// "mkdir /etc/nginx: read-only file system" (the agent's unit grants
// /etc/nginx/conf.d, not its parent, and a path absent at unit start stays
// read-only).
func (m *SiteManager) ensureInclude(ctx context.Context) error {
	if t, err := m.nginx(); err == nil && t.owned {
		return nil
	}
	want := includeBody(m.opts.ConfDir)
	cur, err := os.ReadFile(m.opts.IncludePath)
	switch {
	case err == nil:
		if strings.TrimSpace(string(cur)) != strings.TrimSpace(want) {
			return &codedError{code: "include_conflict",
				msg: m.opts.IncludePath + " exists and was not written by saopanel; refusing to replace it"}
		}
		return nil
	case os.IsNotExist(err):
		if err := os.MkdirAll(filepath.Dir(m.opts.IncludePath), 0o755); err != nil {
			return err
		}
		return writeAtomic(m.opts.IncludePath, []byte(want), 0o644)
	default:
		return err
	}
}

func includeBody(confDir string) string {
	return "# Managed by saopanel; do not edit. Site files live in " + confDir + ".\n" +
		"include " + strings.TrimSuffix(confDir, "/") + "/*.conf;\n"
}

// snapshot copies the current file into .snapshots and prunes old copies. A
// missing file is a valid snapshot: the rollback for a create is a delete.
func (m *SiteManager) snapshot(path, id string) (backup string, old []byte, existed bool, err error) {
	old, err = os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, err
	}
	dir := filepath.Join(m.opts.ConfDir, ".snapshots")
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
	if !validSiteID(id) {
		return errors.New("id must be 1-32 lowercase letters, digits or hyphens")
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

var siteIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func validSiteID(id string) bool { return siteIDPattern.MatchString(id) }

// execSiteTool answers the three site tools. The bool says "this call was mine",
// so execTool's switch keeps only what it owns.
func (a *Agent) execSiteTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	switch call.Tool {
	case "site.read":
		res := a.site.Read(ctx)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.apply":
		var req SiteApplyRequest
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Apply(ctx, req)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	case "site.delete":
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(call.Args, &req); err != nil {
			return siteFrame(id, false, "args_invalid", err.Error(), nil), true
		}
		res := a.site.Delete(ctx, req.ID)
		return siteFrame(id, res.OK, res.Code, res.Msg, res), true
	}
	return protocol.Frame{}, false
}

// siteFrame wraps a site result in the tool envelope.
func siteFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	raw, err := json.Marshal(data)
	if err != nil {
		return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
			OK: false, Code: "internal", Msg: err.Error()}}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw}}
}
