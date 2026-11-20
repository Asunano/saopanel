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
// The operations run as the agent (root), because nginx -t reads the TLS keys
// and /etc/nginx, and reload signals the master.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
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
}

// SiteManager performs the four site operations.
type SiteManager struct {
	opts SiteOptions
	log  *slog.Logger
	run  func(ctx context.Context, bin string, args []string, out io.Writer) error
}

// Defaults are the documented install paths.
const (
	defaultSiteConfDir = "/var/lib/saopanel/site-conf"
	defaultIncludePath = "/etc/nginx/conf.d/saopanel.conf"
	defaultSiteWebRoot = "/www"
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
	return &SiteManager{opts: o, log: lg, run: runNginx}
}

// SiteReadResult is the answer to site.read.
type SiteReadResult struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Dump string `json:"dump,omitempty"`
	Bin  string `json:"bin,omitempty"`
}

// SiteApplyRequest is one rendered file plus the root it needs.
type SiteApplyRequest struct {
	ID   string `json:"id"`
	Conf string `json:"conf"`
	Root string `json:"root,omitempty"`
}

// SiteApplyResult is the answer to site.apply and site.delete.
type SiteApplyResult struct {
	OK         bool   `json:"ok"`
	Code       string `json:"code,omitempty"`
	Msg        string `json:"msg,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
	Backup     string `json:"backup,omitempty"`
	Restored   bool   `json:"restored,omitempty"`
	Output     string `json:"output,omitempty"`
}

// Read returns `nginx -T`. A failing test is still a read: the panel needs the
// error to show why the dump is missing, not a fabricated empty list.
func (m *SiteManager) Read(ctx context.Context) SiteReadResult {
	bin, err := m.nginxBin()
	if err != nil {
		return SiteReadResult{Code: "nginx_missing", Msg: err.Error()}
	}
	out, err := m.runLimited(ctx, maxNginxDump, bin, "-T")
	res := SiteReadResult{Dump: out, Bin: bin}
	if err != nil {
		res.Code, res.Msg = "nginx_test_failed", err.Error()
		return res
	}
	res.OK = true
	return res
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
	if err := os.MkdirAll(m.opts.LogDir, 0o755); err != nil {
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

// ensureRoot creates the web root, and - only when it created the directory -
// drops a placeholder index.html.
//
// The distinction is the whole point: an existing directory belongs to the
// operator and may hold a site that is merely not indexed yet. A directory the
// panel just created holds nothing, and a fresh site that answers 403 because
// the root is empty looks broken to the person who just clicked "create".
func ensureRoot(root, id string) error {
	created := false
	if fi, err := os.Stat(root); os.IsNotExist(err) {
		created = true
		_ = fi
	} else if err != nil {
		return fmt.Errorf("inspect web root: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("create web root: %w", err)
	}
	if !created {
		return nil
	}
	index := filepath.Join(root, "index.html")
	body := "<!doctype html>\n<html><head><meta charset=\"utf-8\">" +
		"<title>" + id + "</title></head>\n<body><h1>" + id + "</h1>" +
		"<p>This site is served by saopanel. Replace this file with your own index.html.</p>" +
		"</body></html>\n"
	if err := writeAtomic(index, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}
	return nil
}

// verifyAndReload runs -t, reloads, and restores the previous file when either
// step fails. On restore it runs -t again and reloads so the old site keeps
// serving.
func (m *SiteManager) verifyAndReload(ctx context.Context, path string, old []byte, existed bool, backup string) SiteApplyResult {
	bin, err := m.nginxBin()
	if err != nil {
		m.restore(path, old, existed)
		return SiteApplyResult{Code: "nginx_missing", Msg: err.Error(), Backup: backup}
	}
	out, err := m.runCapped(ctx, bin, "-t")
	if err != nil {
		restored := m.restore(path, old, existed)
		// Prove the rollback: a restored file that no longer parses is worse
		// than the failure we started with.
		if restored {
			if _, e := m.runCapped(ctx, bin, "-t"); e != nil {
				return SiteApplyResult{Code: "rollback_invalid", Msg: err.Error() + "; restored file also fails -t: " + e.Error(), Backup: backup, Restored: true, Output: out}
			}
		}
		return SiteApplyResult{Code: "nginx_test_failed", Msg: err.Error(), Backup: backup, Restored: restored, Output: out}
	}
	out2, err := m.runCapped(ctx, bin, "-s", "reload")
	if err != nil {
		restored := m.restore(path, old, existed)
		if restored {
			_, _ = m.runCapped(ctx, bin, "-s", "reload")
		}
		return SiteApplyResult{Code: "nginx_reload_failed", Msg: err.Error(), Backup: backup, Restored: restored,
			Output: strings.TrimSpace(out + "\n" + out2)}
	}
	return SiteApplyResult{OK: true, Backup: backup, Output: out}
}

// ensureInclude writes the one include pointer, and refuses to replace a file
// that is not ours.
func (m *SiteManager) ensureInclude(ctx context.Context) error {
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
