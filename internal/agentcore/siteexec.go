package agentcore

// Running nginx from the agent: the one place in this program that starts a
// system binary, which is why it is a file of its own.
//
//lint:allow-exec nginx -t / -T / -s reload with a fixed argv; the binary comes
//lint:allow-exec from site.nginx_bin, is resolved once per call, and is never
//lint:allow-exec passed through a shell.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// nginxTarget is the nginx this host actually runs, and the argv prefix that
// makes every call talk to that instance.
//
// Two deployments exist and they are not interchangeable:
//   - the panel's own web-server app (the store installs nginx or OpenResty):
//     <apps>/nginx/current/sbin/nginx or <apps>/openresty/current/sbin/openresty,
//     started by its unit as `-c <dir>/conf/nginx.conf -p <dir>`. A bare
//     `nginx -t` would read the compiled-in default config, which is not the one
//     serving, and `-s reload` would look for a pid file that is not there.
//   - a distro nginx on PATH, reading /etc/nginx/nginx.conf, where the site
//     directory is tied in by the include pointer.
type nginxTarget struct {
	bin  string
	args []string
	// owned reports that this is the panel's own nginx: it already includes the
	// site-conf directory, so there is no include pointer to write.
	owned bool
	// user is the account the instance serves under (its unit's User=). Empty
	// means "whoever the agent is", which is right for a distro nginx: its
	// master runs as root and opens the logs itself.
	user string
}

// nginx resolves the target. An explicit site.nginx_bin wins (that is how an
// operator points the panel at their own build); otherwise the store's nginx,
// otherwise PATH.
func (m *SiteManager) nginx() (nginxTarget, error) {
	if m.opts.NginxBin != "" && m.opts.NginxBin != "nginx" {
		return m.namedNginx(m.opts.NginxBin)
	}
	if t, ok := m.appNginx(); ok {
		return t, nil
	}
	return m.namedNginx("nginx")
}

// appNginx finds the web-server app the store activated, if any. Nginx and
// OpenResty both provide the web-server capability and cannot be installed
// together; each ships its own binary name (openresty's wrapper is
// sbin/openresty), and both read conf/nginx.conf with the same -c/-p flags.
func (m *SiteManager) appNginx() (nginxTarget, bool) {
	candidates := []struct {
		id  string
		bin string
	}{
		{"nginx", filepath.Join("sbin", "nginx")},
		{"openresty", filepath.Join("sbin", "openresty")},
		{"openresty", filepath.Join("sbin", "nginx")},
	}
	for _, c := range candidates {
		cur := filepath.Join(m.opts.AppsRoot, c.id, "current")
		bin := filepath.Join(cur, c.bin)
		if !isExecutableFile(bin) {
			continue
		}
		return nginxTarget{
			bin:   bin,
			args:  []string{"-c", filepath.Join(cur, "conf", "nginx.conf"), "-p", cur},
			owned: true,
			user:  m.opts.ServiceUser,
		}, true
	}
	return nginxTarget{}, false
}

// NginxStatus resolves the web-server binary without running nginx -T. The
// site list uses it for the readiness KPI instead of the UI inventing "ready".
func (m *SiteManager) NginxStatus() (bin, code, msg string) {
	t, err := m.nginx()
	if err != nil {
		return "", "nginx_missing", err.Error()
	}
	return t.bin, "", ""
}

// namedNginx resolves a configured name or path.
func (m *SiteManager) namedNginx(name string) (nginxTarget, error) {
	if strings.ContainsRune(name, os.PathSeparator) {
		if fi, err := os.Stat(name); err != nil || fi.IsDir() {
			return nginxTarget{}, fmt.Errorf("nginx binary %s is not executable", name)
		}
		return nginxTarget{bin: name}, nil
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nginxTarget{}, fmt.Errorf("nginx is not installed (%s not in PATH)", name)
	}
	return nginxTarget{bin: path}, nil
}

// runCapped runs one nginx command against this target.
func (m *SiteManager) runCapped(ctx context.Context, t nginxTarget, args ...string) (string, error) {
	return m.runLimited(ctx, maxNginxOutput, t.bin, t.full(args...)...)
}

// runTest runs a configuration test (-t, or -T which tests and dumps) as the
// account the instance serves under.
func (m *SiteManager) runTest(ctx context.Context, limit int, t nginxTarget, args ...string) (string, error) {
	bin, argv := m.asService(t, t.full(args...))
	return m.runLimited(ctx, limit, bin, argv...)
}

// setprivCandidates are the fixed install locations of util-linux's setpriv,
// most likely first: Debian and most distributions ship /usr/bin/setpriv,
// Alpine's util-linux package puts it in /bin, and busybox does not ship it at
// all. The slice is a variable only so a test can point it at a fake; it is
// never read from configuration or input.
var setprivCandidates = []string{"/usr/bin/setpriv", "/bin/setpriv"}

// resolveSetpriv returns the absolute path of a setpriv that can switch uid and
// gid, or "" when the host has none.
//
// A full path is used because the agent's PATH is not the operator's; the PATH
// lookup is a last resort for an unusual layout, and is accepted only when it
// is absolute and an executable regular file.
//
// Alpine's base image ships /bin/setpriv as a busybox applet. That setpriv only
// adjusts capabilities and no_new_privs and rejects --reuid/--regid, so for
// this call it is not a setpriv at all: the caller must fall back exactly as on
// a host without one, instead of turning every site save into an "unrecognized
// option" failure.
func resolveSetpriv() string {
	for _, p := range setprivCandidates {
		if usableSetpriv(p) {
			return p
		}
	}
	p, err := exec.LookPath("setpriv")
	if err != nil || !filepath.IsAbs(p) || !usableSetpriv(p) {
		return ""
	}
	return p
}

// usableSetpriv reports whether p is an executable regular file that is not a
// busybox applet. os.Stat follows symlinks, so the executable check alone
// accepts Alpine's /bin/setpriv -> /bin/busybox; EvalSymlinks names the binary
// the link resolves to, which is how the applet is told apart from util-linux.
func usableSetpriv(p string) bool {
	if !isExecutableFile(p) {
		return false
	}
	real, err := filepath.EvalSymlinks(p)
	return err == nil && filepath.Base(real) != "busybox"
}

// isExecutableFile reports whether p is a regular file with an execute bit.
// os.Stat follows symlinks, so a distro's /bin -> /usr/bin symlink resolves to
// the real binary.
func isExecutableFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0
}

// asService rewrites an nginx argv so the process runs as the account the
// instance serves under.
//
// Why: nginx opens its log files while testing the configuration, and creates
// them owned by whoever ran the test. The panel's nginx never runs as root — its
// unit is User=saopanel with CAP_NET_BIND_SERVICE — so a root-run `nginx -t`
// leaves the site's access log root:root 0644, and every reload afterwards
// fails *in the master*, asynchronously, with
//
//	open() ".../blog.access.log" failed (13: Permission denied)
//
// while `nginx -s reload` had already returned 0 and the apply reported success.
// The clean-machine drill caught it as a site that `nginx -T` listed and :80
// answered 404, and again as an install whose config test failed after an
// uninstall/reinstall. Testing as the serving account removes the whole class:
// what `-t` can do, the master can do.
//
// The capability is the one the unit grants: `-t` opens the listening sockets,
// which needs net_bind_service for ports below 1024.
func (m *SiteManager) asService(t nginxTarget, argv []string) (string, []string) {
	if t.user == "" {
		return t.bin, argv
	}
	u, err := m.lookupUser(t.user)
	if err != nil || u.Uid == "0" {
		// No such account means the instance cannot be running either: this is a
		// dev box or a unit test. Run the test as ourselves rather than turning
		// every site save into a puzzling failure.
		return t.bin, argv
	}
	setpriv := resolveSetpriv()
	if setpriv == "" {
		return t.bin, argv
	}
	head := []string{
		"--reuid=" + u.Uid, "--regid=" + u.Gid, "--init-groups",
		"--inh-caps", "+net_bind_service",
		"--ambient-caps", "+net_bind_service",
		"--bounding-set", "+net_bind_service",
		t.bin,
	}
	return setpriv, append(head, argv...)
}

// full is the argv nginx needs: the instance flags first, then the command.
func (t nginxTarget) full(args ...string) []string {
	out := make([]string, 0, len(t.args)+len(args))
	out = append(out, t.args...)
	return append(out, args...)
}

// runLimited bounds stdout+stderr. nginx -T on a real box can be megabytes; a
// tool result is not the place for them, and the read caller has its own cap.
func (m *SiteManager) runLimited(ctx context.Context, limit int, bin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nginxTimeout)
	defer cancel()
	var buf bytes.Buffer
	out := &limitedWriter{w: &buf, n: limit}
	err := m.run(ctx, bin, args, out)
	if err != nil {
		// The binary's own name, not "nginx": a config test runs under setpriv,
		// and "nginx --reuid=996 ..." would read as if nginx had such a flag.
		return buf.String(), fmt.Errorf("%s %s: %w: %s",
			filepath.Base(bin), strings.Join(args, " "), err, strings.TrimSpace(buf.String()))
	}
	return buf.String(), nil
}

func runNginx(ctx context.Context, bin string, args []string, out io.Writer) error {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}

type limitedWriter struct {
	w io.Writer
	n int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n <= 0 {
		return len(p), nil
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.w.Write(p)
	l.n -= n
	return n, err
}

type codedError struct {
	code, msg string
}

// Error is the message alone; the code travels in Code(), which is what the
// frame carries. Prefixing both doubled the code in every UI message.
func (e *codedError) Error() string { return e.msg }
func (e *codedError) Code() string  { return e.code }
