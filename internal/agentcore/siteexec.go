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
//   - the panel's own app (the store installs it): <apps>/nginx/current/sbin/nginx,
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

// appNginx finds the version the store activated, if any.
func (m *SiteManager) appNginx() (nginxTarget, bool) {
	cur := filepath.Join(m.opts.AppsRoot, "nginx", "current")
	bin := filepath.Join(cur, "sbin", "nginx")
	fi, err := os.Stat(bin)
	if err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
		return nginxTarget{}, false
	}
	return nginxTarget{
		bin:   bin,
		args:  []string{"-c", filepath.Join(cur, "conf", "nginx.conf"), "-p", cur},
		owned: true,
		user:  m.opts.ServiceUser,
	}, true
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

// setprivPath is where util-linux keeps the helper. A full path is used because
// the agent's PATH is not the operator's.
const setprivPath = "/usr/bin/setpriv"

// asService rewrites an nginx argv so the process runs as the account the
// instance serves under.
//
// Why: nginx opens its log files while testing the configuration, and creates
// them owned by whoever ran the test. The panel's nginx never runs as root — its
// unit is User=saopanel with CAP_NET_BIND_SERVICE — so a root-run `nginx -t`
// leaves /var/log/saopanel/sites/blog.access.log as root:root 0644, and every
// reload afterwards fails *in the master*, asynchronously, with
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
	if _, err := os.Stat(setprivPath); err != nil {
		return t.bin, argv
	}
	head := []string{
		"--reuid=" + u.Uid, "--regid=" + u.Gid, "--init-groups",
		"--inh-caps", "+net_bind_service",
		"--ambient-caps", "+net_bind_service",
		"--bounding-set", "+net_bind_service",
		t.bin,
	}
	return setprivPath, append(head, argv...)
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
