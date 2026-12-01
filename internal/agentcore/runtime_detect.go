package agentcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

const runtimeProbeTimeout = 2 * time.Second

type runtimeBinarySet struct {
	Paths []string
	Names []string
	Args  []string
}

type runtimeSpec struct {
	Name       string
	AppID      string
	Binaries   runtimeBinarySet
	Units      []string
	ConfigDirs []string
}

func runtimeSpecs(root string) []runtimeSpec {
	layout := paths.Under(root)
	return []runtimeSpec{
		nginxRuntimeSpec(layout),
		phpRuntimeSpec(layout),
		mariadbRuntimeSpec(layout),
		postgresRuntimeSpec(layout),
		redisRuntimeSpec(layout),
	}
}

func nginxRuntimeSpec(layout paths.Layout) runtimeSpec {
	return runtimeSpec{
		Name: "nginx", AppID: "nginx",
		Binaries: runtimeBinarySet{
			Paths: []string{
				"/usr/sbin/nginx", "/usr/bin/nginx",
				filepath.Join(layout.AppCurrent("nginx"), "sbin", "nginx"),
			},
			Names: []string{"nginx"}, Args: []string{"-v"},
		},
		Units:      []string{"nginx.service"},
		ConfigDirs: []string{filepath.Dir(paths.NginxConfDir())},
	}
}

func phpRuntimeSpec(layout paths.Layout) runtimeSpec {
	return runtimeSpec{
		Name: "php-fpm", AppID: "php-fpm",
		Binaries: runtimeBinarySet{
			Paths: []string{
				"/usr/sbin/php-fpm", "/usr/bin/php-fpm",
				filepath.Join(layout.AppCurrent("php-fpm"), "sbin", "php-fpm"),
			},
			Names: []string{
				"php-fpm", "php-fpm8.3", "php-fpm8.2", "php-fpm8.1", "php-fpm8.0",
				"php-fpm7.4",
			},
			Args: []string{"-v"},
		},
		Units: []string{
			"php-fpm.service", "php8.3-fpm.service", "php8.2-fpm.service",
			"php8.1-fpm.service", "php8.0-fpm.service", "php7.4-fpm.service",
			"php-fpm8.3.service", "php-fpm8.2.service",
		},
		ConfigDirs: []string{"/etc/php", "/etc/php-fpm.d"},
	}
}

func mariadbRuntimeSpec(layout paths.Layout) runtimeSpec {
	return runtimeSpec{
		Name: "mariadb", AppID: "mariadb",
		Binaries: runtimeBinarySet{
			Paths: []string{
				"/usr/sbin/mariadbd", "/usr/sbin/mysqld",
				"/usr/bin/mariadbd", "/usr/bin/mysqld",
				// sbin/mariadb is the manifest's executable: a wrapper that
				// exports the package's LD_LIBRARY_PATH and execs mariadbd
				// through the bundled loader.
				filepath.Join(layout.AppCurrent("mariadb"), "sbin", "mariadb"),
				filepath.Join(layout.AppCurrent("mariadb"), "rootfs", "usr", "libexec-mariadb", "mariadbd"),
			},
			Names: []string{"mariadbd", "mysqld"}, Args: []string{"--version"},
		},
		Units:      []string{"mariadb.service", "mysql.service"},
		ConfigDirs: []string{"/etc/mysql", "/etc/my.cnf.d"},
	}
}

func postgresRuntimeSpec(layout paths.Layout) runtimeSpec {
	return runtimeSpec{
		Name: "postgresql", AppID: "postgresql",
		Binaries: runtimeBinarySet{
			Paths: []string{
				"/usr/lib/postgresql/18/bin/postgres", "/usr/lib/postgresql/17/bin/postgres",
				"/usr/lib/postgresql/16/bin/postgres", "/usr/lib/postgresql/15/bin/postgres",
				// sbin/postgres is the manifest's executable (the wrapper that
				// answers --version with the package's loader and libraries).
				filepath.Join(layout.AppCurrent("postgresql"), "sbin", "postgres"),
				filepath.Join(layout.AppCurrent("postgresql"), "rootfs", "usr", "libexec", "postgresql16", "postgres"),
			},
			Names: []string{"postgres"}, Args: []string{"--version"},
		},
		Units: []string{
			"postgresql.service", "postgresql-18.service", "postgresql-17.service",
			"postgresql-16.service", "postgresql-15.service", "postgresql-14.service",
		},
		ConfigDirs: []string{"/etc/postgresql"},
	}
}

func redisRuntimeSpec(layout paths.Layout) runtimeSpec {
	return runtimeSpec{
		Name: "redis", AppID: "redis",
		Binaries: runtimeBinarySet{
			Paths: []string{
				"/usr/bin/redis-server", "/usr/sbin/redis-server",
				filepath.Join(layout.AppCurrent("redis"), "sbin", "redis"),
				filepath.Join(layout.AppCurrent("redis"), "rootfs", "usr", "libexec-redis", "redis-server"),
				filepath.Join(layout.AppCurrent("redis"), "rootfs", "usr", "bin", "redis-server"),
				filepath.Join(layout.AppCurrent("redis"), "sbin", "redis-server"),
			},
			Names: []string{"redis-server"}, Args: []string{"--version"},
		},
		Units:      []string{"redis-server.service", "redis.service"},
		ConfigDirs: []string{"/etc/redis"},
	}
}

type runtimeDetector struct {
	root       string
	runner     runtimeRunner
	systemdDir string
	// The two paths the takeover writes, resolved the same way newNginxManager
	// resolves them, so a custom site.conf_dir / include path is recognised.
	siteConfDir string
	includePath string
	// nginxPointers are where nginx.adopt may leave its include pointer
	// symlink. A field so a test never touches /etc/nginx.
	nginxPointers []string
	specs         []runtimeSpec
}

func newRuntimeDetector(root string, site SiteOptions) *runtimeDetector {
	if strings.TrimSpace(root) == "" {
		root = paths.Root()
	}
	layout := paths.Under(root)
	siteConfDir := strings.TrimSpace(site.ConfDir)
	if siteConfDir == "" {
		siteConfDir = layout.SiteConf()
	}
	includePath := strings.TrimSpace(site.IncludePath)
	if includePath == "" {
		includePath = layout.NginxInclude()
	}
	return &runtimeDetector{
		root: root, runner: execRuntimeRunner{}, systemdDir: "/run/systemd/system",
		siteConfDir: siteConfDir, includePath: includePath,
		nginxPointers: nginxPointerPaths(),
	}
}

func (d *runtimeDetector) Detect(ctx context.Context) (protocol.RuntimeDetectResult, error) {
	out := protocol.RuntimeDetectResult{Systemd: true}
	systemctl, ok := d.systemd(ctx)
	if !ok {
		out.Systemd = false
		out.SystemdCode = protocol.CodeSystemdUnavailable
	}
	specs := d.specs
	if len(specs) == 0 {
		specs = runtimeSpecs(d.root)
	}
	for _, spec := range specs {
		out.Runtimes = append(out.Runtimes, d.detectOne(ctx, spec, systemctl))
	}
	return out, nil
}

func (d *runtimeDetector) detectOne(ctx context.Context, spec runtimeSpec, systemctl string) protocol.RuntimeStatus {
	status := protocol.RuntimeStatus{Name: spec.Name}
	switch {
	case appCurrentExists(d.root, spec.AppID):
		status.ManagedByPanel = true
		d.managedStatus(&status, spec)
	case spec.AppID == "nginx" && d.hostNginxAdopted():
		// A distro nginx tied to the panel through the pointer symlink is
		// managed in the sense the UI needs: there is nothing left to adopt.
		// It is still the host's binary with the host's version, so it is
		// probed like an unmanaged one.
		status.ManagedByPanel = true
		d.hostStatus(&status, ctx, spec)
	default:
		d.hostStatus(&status, ctx, spec)
	}
	for _, dir := range spec.ConfigDirs {
		info, err := os.Stat(dir)
		status.ConfigPaths = append(status.ConfigPaths, protocol.RuntimeConfigPath{
			Path: dir, Exists: err == nil && info.IsDir(),
		})
	}
	if systemctl != "" {
		status.Units = d.units(ctx, systemctl, spec.Units)
	}
	return status
}

// hostStatus fills a runtime the panel did not install: the binary is found
// by the fixed candidate list and the version is the daemon's own banner.
func (d *runtimeDetector) hostStatus(status *protocol.RuntimeStatus, ctx context.Context, spec runtimeSpec) {
	bin, ok := d.binary(spec.Binaries)
	if !ok {
		return
	}
	status.Available = true
	status.Binary = bin
	status.Version, status.VersionCode = d.version(ctx, bin, spec.Binaries.Args)
}

// managedStatus fills a runtime the panel installed itself: the package's
// own entry point is the binary, and the version comes from the manifest the
// build wrote into the package. Nothing is executed.
func (d *runtimeDetector) managedStatus(status *protocol.RuntimeStatus, spec runtimeSpec) {
	status.VersionCode = "managed"
	current := paths.Under(d.root).AppCurrent(spec.AppID)
	for _, path := range spec.Binaries.Paths {
		if !underPath(path, current) {
			continue
		}
		if executable(path) {
			status.Available = true
			status.Binary = path
			break
		}
	}
	status.Version = packageVersion(filepath.Join(current, "manifest.json"), spec.AppID)
}

var packageVersionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+~-]{0,63}$`)

// packageVersion reads the version the app build recorded in the package's
// manifest.json. A manifest for another app, or a version that is not a
// plain token, is ignored rather than shown.
func packageVersion(path, appID string) string {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) > 16<<10 {
		return ""
	}
	var m struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.ID != appID || !packageVersionRE.MatchString(m.Version) {
		return ""
	}
	return m.Version
}

// underPath reports whether path is inside dir (not dir itself).
func underPath(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func (d *runtimeDetector) binary(set runtimeBinarySet) (string, bool) {
	for _, path := range set.Paths {
		if executable(path) {
			return path, true
		}
	}
	for _, name := range set.Names {
		if path, err := d.runner.LookPath(name); err == nil && executable(path) {
			return path, true
		}
	}
	return "", false
}

func (d *runtimeDetector) version(ctx context.Context, bin string, args []string) (string, string) {
	runCtx, cancel := context.WithTimeout(ctx, runtimeProbeTimeout)
	defer cancel()
	stdout, stderr, err := d.runner.Run(runCtx, bin, args...)
	text := normalizeRuntimeVersion(runtimeOutput(stdout, stderr))
	if err != nil && text == "" {
		return "", "probe_failed"
	}
	if err != nil {
		return text, "probe_failed"
	}
	return text, ""
}

// normalizeRuntimeVersion keeps the stable part of a version probe. nginx
// writes "nginx version: nginx/1.24.0"; MariaDB and Redis write their first
// banner line directly. Keeping the full probe output makes the API field
// depend on the daemon's banner formatting, so use one non-empty line and
// remove nginx's label.
func normalizeRuntimeVersion(raw []byte) string {
	text := strings.ToValidUTF8(string(raw), "\uFFFD")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		const prefix = "nginx version:"
		if len(line) >= len(prefix) && strings.EqualFold(line[:len(prefix)], prefix) {
			line = strings.TrimSpace(line[len(prefix):])
		}
		return line
	}
	return ""
}

func (d *runtimeDetector) systemd(ctx context.Context) (string, bool) {
	dir := d.systemdDir
	if dir == "" {
		dir = "/run/systemd/system"
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", false
	}
	path, err := d.runner.LookPath("systemctl")
	if err != nil {
		return "", false
	}
	return path, true
}

func (d *runtimeDetector) units(ctx context.Context, systemctl string, names []string) []protocol.RuntimeUnit {
	out := make([]protocol.RuntimeUnit, 0, len(names))
	for _, name := range names {
		runCtx, cancel := context.WithTimeout(ctx, runtimeProbeTimeout)
		stdout, stderr, err := d.runner.Run(runCtx, systemctl,
			"show", "-p", "ActiveState,LoadState,FragmentPath", name)
		cancel()
		if err != nil && len(runtimeOutput(stdout, stderr)) == 0 {
			continue
		}
		unit := parseUnit(name, runtimeOutput(stdout, stderr))
		if unit.LoadState == "not-found" || unit.LoadState == "" && unit.ActiveState == "" {
			continue
		}
		out = append(out, unit)
	}
	return out
}

func parseUnit(name string, raw []byte) protocol.RuntimeUnit {
	out := protocol.RuntimeUnit{Name: name}
	for _, line := range strings.Split(string(raw), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "ActiveState":
			out.ActiveState = value
		case "LoadState":
			out.LoadState = value
		case "FragmentPath":
			out.FragmentPath = value
		}
	}
	return out
}

func appCurrentExists(root, appID string) bool {
	path := paths.Under(root).AppCurrent(appID)
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func executable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
