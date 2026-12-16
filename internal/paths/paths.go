// Package paths is the only place that knows where anything lives.
//
// The panel keeps every file it owns under one root (/opt/saopanel by default):
// programs, application packages, panel state, site sources, logs and the unit
// bodies. Three pointers stay outside it because the host dictates them — the
// systemd unit directory, the host nginx include directory, and /run for
// sockets. docs/design/path-model.md is the specification; this package is its
// executable form, and lint-arch refuses a root path literal anywhere else.
//
// Two layers: Layout is one rooted tree, so a caller that carries a root (the
// policy with an injected data directory, a test) derives paths from it without
// touching global state; the package-level functions are the same tree for the
// process's own root.
package paths

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// LayoutVersion is the version of the directory layout described by
// docs/design/path-model.md. It is written to <root>/.layout at install time and
// read at startup: a panel that finds another number says so instead of running
// against a tree it does not understand.
const LayoutVersion = 1

// DefaultRoot is where install.sh puts everything.
const DefaultRoot = "/opt/saopanel"

// root is the resolved root for this process. Empty means "fall back to
// DefaultRoot".
var root string

// SetRoot pins the root for this process: --root, then SAOPANEL_ROOT, then the
// deployment default. An empty value clears the pin and restores the fallback,
// which is what a test does after it is done.
func SetRoot(dir string) {
	root = strings.TrimSpace(dir)
}

// Root is the tree everything else in this package is derived from: what
// SetRoot pinned, else SAOPANEL_ROOT (the name the help text documents), else
// the deployment default. SAOPANEL_DATA is the pre-single-root alias the panel's
// config loader still accepts, so the command line honours it too.
func Root() string {
	if root != "" {
		return filepath.Clean(root)
	}
	for _, key := range []string{"SAOPANEL_ROOT", "SAOPANEL_DATA"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return filepath.Clean(v)
		}
	}
	return DefaultRoot
}

// Layout is one rooted tree. Under("") is the deployment default.
type Layout struct{ root string }

// Under builds the layout of a given root. An empty root means the deployment
// default; the result is always cleaned, so a trailing slash cannot produce
// "//" in every derived path.
func Under(root string) Layout {
	if strings.TrimSpace(root) == "" {
		root = DefaultRoot
	}
	return Layout{root: filepath.Clean(root)}
}

// Default is this process's layout.
func Default() Layout { return Under(Root()) }

// Root is the tree this layout describes.
func (l Layout) Root() string { return l.root }

func (l Layout) join(parts ...string) string {
	return filepath.Join(append([]string{l.root}, parts...)...)
}

// Slot directories.
func (l Layout) Bin() string       { return l.join("bin") }
func (l Layout) Etc() string       { return l.join("etc") }
func (l Layout) Share() string     { return l.join("share") }
func (l Layout) Manifests() string { return l.join("share", "manifests") }
func (l Layout) Units() string     { return l.join("units") }
func (l Layout) Apps() string      { return l.join("apps") }
func (l Layout) Data() string      { return l.join("data") }
func (l Layout) State() string     { return l.join("state") }
func (l Layout) WWW() string       { return l.join("www") }
func (l Layout) Log() string       { return l.join("log") }

// LayoutFile is the file that records LayoutVersion.
func (l Layout) LayoutFile() string { return l.join(".layout") }

// OnDiskVersion reads LayoutFile. ok is false when the file is absent, which a
// checkout, a test and a container all are: that is not an error. The caller
// decides what a missing file means for it.
func (l Layout) OnDiskVersion() (version int, ok bool, err error) {
	raw, err := os.ReadFile(l.LayoutFile())
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, false, fmt.Errorf("%s: %w", l.LayoutFile(), err)
	}
	return v, true, nil
}

// Configuration.
func (l Layout) PanelConfig() string { return l.join("etc", "panel.yaml") }
func (l Layout) AgentDir() string    { return l.join("etc", "agent") }
func (l Layout) AgentConfig() string { return l.join("etc", "agent", "agent.yaml") }
func (l Layout) AgentToken() string  { return l.join("etc", "agent", "token") }

// AgentAPIToken is the bearer token the agent's loopback HTTP API accepts. It
// is separate from the node credential in state/node.token.
func (l Layout) AgentAPIToken() string { return l.join("etc", "agent", "api.token") }

// NginxInclude is the file a host nginx includes. /etc/nginx/conf.d holds a
// symlink to it; the panel never writes into the host's directory itself.
func (l Layout) NginxInclude() string { return l.join("etc", "nginx", "saopanel.conf") }

// Panel state.
func (l Layout) DB() string              { return l.join("state", "saopanel.db") }
func (l Layout) NodeDB() string          { return l.join("state", "node.db") }
func (l Layout) NodeToken() string       { return l.join("state", "node.token") }
func (l Layout) AI() string              { return l.join("state", "ai") }
func (l Layout) AIKey() string           { return l.join("state", "ai", "master.key") }
func (l Layout) Secrets() string         { return l.join("state", "secrets") }
func (l Layout) DatabaseSecrets() string { return l.join("state", "secrets", "databases") }

// DatabasePasswordKey encrypts the database passwords the panel itself created.
// It is a credential like AuthKey: losing it makes every stored password
// unreadable, so it belongs in the same backup as the password store file.
func (l Layout) DatabasePasswordKey() string {
	return l.join("state", "secrets", "database-passwords.key")
}

// DatabasePasswordStore is the ciphertext file next to that key. It never holds
// a plaintext password.
func (l Layout) DatabasePasswordStore() string {
	return l.join("state", "secrets", "database-passwords.json")
}

// AuthKey encrypts the administrator TOTP secret. It is a credential file:
// losing it makes an enabled second factor unverifiable, so it belongs in the
// same backup as state/saopanel.db.
func (l Layout) AuthKey() string { return l.join("state", "secrets", "auth.key") }

// SSHKey encrypts the credentials of external SSH targets. It is a credential
// in the same class as AuthKey: 0600 under state/secrets, written once before
// the first target row exists and never derived from the database.
func (l Layout) SSHKey() string { return l.join("state", "secrets", "ssh.key") }

// DockerRegistryKey encrypts the private registry passwords the panel stores.
// It is a credential like SSHKey: a backup of saopanel.db alone must not reveal
// a registry password, and losing the key must be reported instead of silently
// minting a new one.
func (l Layout) DockerRegistryKey() string {
	return l.join("state", "secrets", "docker-registry.key")
}

// Docker-owned data. P11 fixes one tree for everything the panel itself creates
// for Docker; the old <root>/compose root is not read or written any more.
func (l Layout) DockerRoot() string { return l.join("docker") }
func (l Layout) DockerData() string { return l.join("docker", "data") }
func (l Layout) ComposeRoot() string {
	return l.join("docker", "compose")
}
func (l Layout) BindsRoot() string { return l.join("docker", "binds") }
func (l Layout) ComposeBackupsRoot() string {
	return l.join("docker", "backups", "compose")
}

// ProjectBackupsRoot is the P12 project bundle tree:
// docker/backups/projects/<project>/<timestamp>.tar.gz.
func (l Layout) ProjectBackupsRoot() string {
	return l.join("docker", "backups", "projects")
}

// ContainerBackupsRoot is the P12 standalone-container bundle tree:
// docker/backups/containers/<container>/<timestamp>.tar.gz.
func (l Layout) ContainerBackupsRoot() string {
	return l.join("docker", "backups", "containers")
}

func (l Layout) SiteConf() string { return l.join("state", "site-conf") }

// PanelPrivateKey is the Ed25519 seed the panel signs approval tokens with.
// It is a credential in the same class as AuthKey: 0600, under state/secrets,
// and never copied to the agent or the browser.
func (l Layout) PanelPrivateKey() string { return l.join("state", "secrets", "panel_ed25519.key") }

// AgentPanelPubKey is the public half of PanelPrivateKey, published where the
// agent reads its trust anchor. It is public material and may be 0644.
func (l Layout) AgentPanelPubKey() string {
	return l.join("etc", "agent", "panel_ed25519.pub")
}
func (l Layout) SiteTrash() string { return l.join("state", "site-trash") }
func (l Layout) Certs() string     { return l.join("state", "certs") }
func (l Layout) Acme() string      { return l.join("state", "acme") }
func (l Layout) Backups() string   { return l.join("state", "backups") }
func (l Layout) Snapshots() string { return l.join("state", "snapshots") }
func (l Layout) Work() string      { return l.join("state", "work") }

// Uploads is the staging directory of chunked uploads. It is agent-owned
// state, not a user path: a session's bytes live here until complete() streams
// them through the write pipeline, and a cancel/expiry removes them. Nothing
// else may use it as a target.
func (l Layout) Uploads() string { return l.join("state", "uploads") }

// AIAttachments is the agent-owned storage root of chat attachments (P9-6,
// §3.7.5). The panel keeps only metadata and a hash; the bytes stay on the node
// the attachment was uploaded to. The session and attachment ids are path
// segments, so callers must validate them before joining (AIAttachment does).
func (l Layout) AIAttachments() string { return l.join("state", "ai", "attachments") }

// AIAttachment is one attachment directory:
// state/ai/attachments/<session>/<attachment-id>/.
func (l Layout) AIAttachment(session, id string) string {
	return l.join("state", "ai", "attachments", session, id)
}

// SiteConfFile is the rendered configuration of one site.
func (l Layout) SiteConfFile(id string) string { return l.join("state", "site-conf", id+".conf") }

// DatabaseBackups is one database's backup directory.
func (l Layout) DatabaseBackups(id string) string {
	return l.join("state", "backups", "databases", id)
}

// Site sources and logs.
func (l Layout) SiteRoot(id string) string { return l.join("www", id) }
func (l Layout) SiteLogs() string          { return l.join("log", "sites") }
func (l Layout) SiteLog(id, kind string) string {
	return l.join("log", "sites", id+"."+kind+".log")
}
func (l Layout) AppLog(id string) string { return l.join("log", "apps", id+".log") }

// Application packages: <root>/apps/<id>/<version>-<build>, with current as the
// only pointer a unit reads.
func (l Layout) App(id string) string             { return l.join("apps", id) }
func (l Layout) AppVersion(id, dir string) string { return l.join("apps", id, dir) }
func (l Layout) AppCurrent(id string) string      { return l.join("apps", id, "current") }

// AppData is an application's mutable data. Kept out of the version tree on
// purpose: an upgrade replaces the tree, a reinstall keeps the data.
func (l Layout) AppData(id string) string { return l.join("data", id) }

// RunDir is where sockets and pid files live: tmpfs, because neither survives a
// reboot and a stale pid lying about a running service is worse than no pid.
// SAOPANEL_RUN_DIR exists so a test does not write into the machine's /run.
func RunDir() string {
	if v := strings.TrimSpace(os.Getenv("SAOPANEL_RUN_DIR")); v != "" {
		return filepath.Clean(v)
	}
	return "/run/saopanel"
}

// Pointers the host dictates, identical for every layout.
func UnitDir() string      { return "/etc/systemd/system" }
func NginxConfDir() string { return "/etc/nginx/conf.d" }

var phpVersionPattern = regexp.MustCompile(`^\d+\.\d+$`)

// PHPSocket is the fastcgi socket of one PHP version. The version is the only
// input and it is checked first: a value that is not a version must not become
// a path that points somewhere else.
func PHPSocket(version string) (string, bool) {
	if !phpVersionPattern.MatchString(version) {
		return "", false
	}
	return filepath.Join(RunDir(), "php", "php-fpm"+strings.ReplaceAll(version, ".", "")+".sock"), true
}

// The process's own layout, for code that has no root in hand.
func Bin() string       { return Default().Bin() }
func Etc() string       { return Default().Etc() }
func Share() string     { return Default().Share() }
func Manifests() string { return Default().Manifests() }
func Units() string     { return Default().Units() }
func Apps() string      { return Default().Apps() }
func Data() string      { return Default().Data() }
func State() string     { return Default().State() }
func WWW() string       { return Default().WWW() }
func Log() string       { return Default().Log() }

func LayoutFile() string    { return Default().LayoutFile() }
func PanelConfig() string   { return Default().PanelConfig() }
func AgentDir() string      { return Default().AgentDir() }
func AgentConfig() string   { return Default().AgentConfig() }
func AgentToken() string    { return Default().AgentToken() }
func AgentAPIToken() string { return Default().AgentAPIToken() }
func NginxInclude() string  { return Default().NginxInclude() }

func DB() string                 { return Default().DB() }
func NodeDB() string             { return Default().NodeDB() }
func NodeToken() string          { return Default().NodeToken() }
func AI() string                 { return Default().AI() }
func AIKey() string              { return Default().AIKey() }
func Secrets() string            { return Default().Secrets() }
func DockerRegistryKey() string  { return Default().DockerRegistryKey() }
func DockerRoot() string         { return Default().DockerRoot() }
func DockerData() string         { return Default().DockerData() }
func ComposeRoot() string        { return Default().ComposeRoot() }
func BindsRoot() string          { return Default().BindsRoot() }
func ComposeBackupsRoot() string { return Default().ComposeBackupsRoot() }

// ProjectBackupsRoot is Default().ProjectBackupsRoot().
func ProjectBackupsRoot() string { return Default().ProjectBackupsRoot() }

// ContainerBackupsRoot is Default().ContainerBackupsRoot().
func ContainerBackupsRoot() string { return Default().ContainerBackupsRoot() }
func DatabaseSecrets() string      { return Default().DatabaseSecrets() }
func AuthKey() string              { return Default().AuthKey() }
func SSHKey() string               { return Default().SSHKey() }
func PanelPrivateKey() string      { return Default().PanelPrivateKey() }
func AgentPanelPubKey() string {
	return Default().AgentPanelPubKey()
}
func SiteConf() string  { return Default().SiteConf() }
func SiteTrash() string { return Default().SiteTrash() }
func Certs() string     { return Default().Certs() }
func Acme() string      { return Default().Acme() }
func Backups() string   { return Default().Backups() }
func Snapshots() string { return Default().Snapshots() }
func Work() string      { return Default().Work() }

func SiteConfFile(id string) string    { return Default().SiteConfFile(id) }
func DatabaseBackups(id string) string { return Default().DatabaseBackups(id) }
func AIAttachments() string            { return Default().AIAttachments() }
func AIAttachment(session, id string) string {
	return Default().AIAttachment(session, id)
}
func SiteRoot(id string) string        { return Default().SiteRoot(id) }
func SiteLogs() string                 { return Default().SiteLogs() }
func SiteLog(id, kind string) string   { return Default().SiteLog(id, kind) }
func AppLog(id string) string          { return Default().AppLog(id) }
func App(id string) string             { return Default().App(id) }
func AppVersion(id, dir string) string { return Default().AppVersion(id, dir) }
func AppCurrent(id string) string      { return Default().AppCurrent(id) }
func AppData(id string) string         { return Default().AppData(id) }
