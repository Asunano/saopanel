// Package paths is the only place that knows where anything lives.
//
// The panel keeps every file it owns under one root (/opt/saopanel by default):
// programs, application packages, panel state, site sources, logs and the unit
// bodies. Three pointers stay outside it because the host dictates them — the
// systemd unit directory, the host nginx include directory, and /run for
// sockets. docs/design/path-model.md is the specification; this package is its
// executable form, and lint-arch refuses a root path literal anywhere else.
package paths

import (
	"path/filepath"
	"regexp"
	"strings"
)

// LayoutVersion is the version of the directory layout described by
// docs/design/path-model.md. It is written to <root>/.layout at install time and
// read at startup: a panel that finds another number says so instead of running
// against a tree it does not understand.
const LayoutVersion = 1

// DefaultRoot is where install.sh puts everything.
const DefaultRoot = "/opt/saopanel"

// root is the resolved root for this process. Empty means "ask the environment,
// then fall back to DefaultRoot".
var root string

// SetRoot pins the root for this process: --root, then SAOPANEL_ROOT, then the
// deployment default. An empty value clears the pin and restores the fallback,
// which is what a test does after it is done.
func SetRoot(dir string) {
	root = strings.TrimSpace(dir)
}

// Root is the tree everything else in this package is derived from.
func Root() string {
	if root != "" {
		return filepath.Clean(root)
	}
	return DefaultRoot
}

// LayoutFile is the file that records LayoutVersion.
func LayoutFile() string { return join(".layout") }

// Slot directories.
func Bin() string       { return join("bin") }
func Etc() string       { return join("etc") }
func Share() string     { return join("share") }
func Manifests() string { return join("share", "manifests") }
func Units() string     { return join("units") }
func Apps() string      { return join("apps") }
func Data() string      { return join("data") }
func State() string     { return join("state") }
func WWW() string       { return join("www") }
func Log() string       { return join("log") }

// Panel and agent configuration.
func PanelConfig() string { return join("etc", "panel.yaml") }
func AgentDir() string    { return join("etc", "agent") }
func AgentConfig() string { return join("etc", "agent", "agent.yaml") }
func AgentToken() string  { return join("etc", "agent", "token") }

// NginxInclude is the file a host nginx includes. /etc/nginx/conf.d holds a
// symlink to it; the panel never writes into the host's directory itself.
func NginxInclude() string { return join("etc", "nginx", "saopanel.conf") }

// Panel state.
func DB() string                    { return join("state", "saopanel.db") }
func NodeToken() string             { return join("state", "node.token") }
func AI() string                    { return join("state", "ai") }
func AIKey() string                 { return join("state", "ai", "master.key") }
func Secrets() string               { return join("state", "secrets") }
func DatabaseSecrets() string       { return join("state", "secrets", "databases") }
func SiteConf() string              { return join("state", "site-conf") }
func SiteTrash() string             { return join("state", "site-trash") }
func Certs() string                 { return join("state", "certs") }
func Acme() string                  { return join("state", "acme") }
func Backups() string               { return join("state", "backups") }
func Snapshots() string             { return join("state", "snapshots") }
func Work() string                  { return join("state", "work") }
func SiteConfFile(id string) string { return join("state", "site-conf", id+".conf") }
func DatabaseBackups(id string) string {
	return join("state", "backups", "databases", id)
}

// Site sources.
func SiteRoot(id string) string { return join("www", id) }

// Site logs and application logs.
func SiteLogs() string               { return join("log", "sites") }
func SiteLog(id, kind string) string { return join("log", "sites", id+"."+kind+".log") }
func AppLog(id string) string        { return join("log", "apps", id+".log") }

// Application packages: <root>/apps/<id>/<version>-<build>, with current as the
// only pointer a unit reads.
func App(id string) string             { return join("apps", id) }
func AppVersion(id, dir string) string { return join("apps", id, dir) }
func AppCurrent(id string) string      { return join("apps", id, "current") }

// Application mutable data. Kept out of the version tree on purpose: an upgrade
// replaces the tree, a reinstall keeps the data.
func AppData(id string) string { return join("data", id) }

// Pointers the host dictates.
func RunDir() string       { return "/run/saopanel" }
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

func join(parts ...string) string {
	return filepath.Join(append([]string{Root()}, parts...)...)
}
