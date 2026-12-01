package agentcore

// Which nginx serves, and as whom: the store's binary with its own -c/-p, the
// config test under the account the unit runs as, and the log files that test
// leaves behind.

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestAppNginxRunsWithItsOwnConfig: when the store installed nginx, that is the
// nginx that serves, and it was started with -c <dir>/conf/nginx.conf -p <dir>.
// A bare `nginx -t` would read the compiled-in config instead, i.e. test a
// different server than the one on :80, and `-s reload` would look for a pid
// file that is not there.
//
// Found on the clean-machine drill: the host had no /etc/nginx at all (no distro
// package), and every site apply failed with "mkdir /etc/nginx: read-only file
// system" before it even reached nginx.
func TestAppNginxRunsWithItsOwnConfig(t *testing.T) {
	dir := t.TempDir()
	apps := filepath.Join(dir, "apps")
	cur := writeAppNginx(t, dir)

	fake := &fakeNginx{}
	m := NewSiteManager(SiteOptions{
		AppsRoot:    apps,
		ConfDir:     filepath.Join(dir, "site-conf"),
		IncludePath: filepath.Join(dir, "etc-nginx", "conf.d", "saopanel.conf"),
		WebRoot:     filepath.Join(dir, "www"),
		LogDir:      filepath.Join(dir, "logs"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.run = fake.run
	m.lookupUser = noServiceUser

	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server {\n    listen 80;\n}\n", Root: filepath.Join(dir, "www", "blog")})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	want := []string{"-c", filepath.Join(cur, "conf", "nginx.conf"), "-p", cur, "-t"}
	if len(fake.calls) == 0 {
		t.Fatal("nginx was never run")
	}
	got := fake.calls[0]
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("first call = %v, want %v", got, want)
	}
	if _, err := os.Stat(m.opts.IncludePath); !os.IsNotExist(err) {
		t.Fatalf("the include pointer was written for the panel's own nginx (%v)", err)
	}
}

// TestConfigTestRunsAsTheServingAccount: nginx opens its log files while testing
// the configuration and creates them owned by whoever ran the test. The store's
// nginx serves as saopanel, so a root-run `nginx -t` leaves a site log as
// root:root, and the master then fails
// every reload with "Permission denied" — after `-s reload` already returned 0.
// The clean-machine drill saw it as a 404 site that `nginx -T` listed, and as a
// reinstall whose config test could not open the logs of the sites it inherited.
//
// So the test drops to the serving account, with the one capability the unit
// grants: `-t` opens the listening sockets.
func TestConfigTestRunsAsTheServingAccount(t *testing.T) {
	wantSetpriv := resolveSetpriv()
	t.Logf("setpriv resolved to %q on this host", wantSetpriv)
	if wantSetpriv == "" {
		// A minimal host has no setpriv at all. Point the resolver at a
		// stand-in so the argv contract is still asserted here; on Alpine and
		// Debian the real helper is found and this branch is not taken.
		wantSetpriv = filepath.Join(t.TempDir(), "setpriv")
		writeExec(t, wantSetpriv, 0o755)
		withSetprivCandidates(t, wantSetpriv)
	}
	m, fake, dir := newTestSite(t)
	cur := writeAppNginx(t, dir)
	m.opts.NginxBin = ""
	m.opts.AppsRoot = filepath.Join(dir, "apps")
	m.lookupUser = func(name string) (*user.User, error) {
		if name != "saopanel" {
			t.Fatalf("looked up %q, want the service account", name)
		}
		return &user.User{Uid: "1001", Gid: "1001", Username: "saopanel"}, nil
	}

	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server {\n    listen 80;\n}\n"})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	want := strings.Join([]string{
		"--reuid=1001", "--regid=1001", "--init-groups",
		"--inh-caps", "+net_bind_service",
		"--ambient-caps", "+net_bind_service",
		"--bounding-set", "+net_bind_service",
		filepath.Join(cur, "sbin", "nginx"),
		"-c", filepath.Join(cur, "conf", "nginx.conf"), "-p", cur, "-t",
	}, " ")
	if got := strings.Join(fake.calls[0], " "); got != want {
		t.Fatalf("config test = %q\nwant %q", got, want)
	}
	if fake.bins[0] != wantSetpriv {
		t.Fatalf("config test ran %q, want %q", fake.bins[0], wantSetpriv)
	}
	if !isExecutableFile(wantSetpriv) {
		t.Fatalf("setpriv %q is not an executable regular file", wantSetpriv)
	}
	// The reload stays with the agent: it is root, it signals a master it did not
	// start as a different account, and the pid file is readable.
	wantReload := strings.Join([]string{
		"-c", filepath.Join(cur, "conf", "nginx.conf"), "-p", cur, "-s", "reload",
	}, " ")
	if last := fake.calls[len(fake.calls)-1]; strings.Join(last, " ") != wantReload {
		t.Fatalf("reload = %v, want %q", last, wantReload)
	}
}

// writeAppNginx lays out <dir>/apps/nginx/current the way the store does.
func writeAppNginx(t *testing.T, dir string) string {
	t.Helper()
	cur := filepath.Join(dir, "apps", "nginx", "current")
	for _, d := range []string{filepath.Join(cur, "sbin"), filepath.Join(cur, "conf")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cur, "sbin", "nginx"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cur, "conf", "nginx.conf"), []byte("events {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return cur
}

// TestApplyReownsLogsLeftByARootRun: machines that already ran the buggy build
// have root-owned log files, and no reinstall can pass its config test until
// they belong to the account that writes them. The next save repairs them.
func TestApplyReownsLogsLeftByARootRun(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to hand a directory to another uid")
	}
	m, _, dir := newTestSite(t)
	const service = 4242
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The parent stands in for the site log directory, which install.sh hands
	// to the service account; the directory and the file are what the old
	// root-run -t left behind.
	for _, p := range []string{dir, filepath.Join(dir, "logs")} {
		if err := os.Chown(p, service, service); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(dir, "logs", "blog.access.log")
	if err := os.WriteFile(stale, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(stale, 0, 0); err != nil {
		t.Fatal(err)
	}

	if res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server {\n    listen 80;\n}\n"}); !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	fi, err := os.Stat(stale)
	if err != nil {
		t.Fatal(err)
	}
	if st := fi.Sys().(*syscall.Stat_t); int(st.Uid) != service || int(st.Gid) != service {
		t.Fatalf("log file owner = %d:%d, want %d:%d", st.Uid, st.Gid, service, service)
	}
}

// TestPrepareCreatesTheLogDirAtStart: the agent repairs the site log directory
// once at start. On an upgraded machine that is the difference between "the
// store's install test opens logs an older build left as root" and a working
// install, and on a fresh one it costs a mkdir.
func TestPrepareCreatesTheLogDirAtStart(t *testing.T) {
	m, _, _ := newTestSite(t)
	if err := m.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	fi, err := os.Stat(m.opts.LogDir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("log dir after prepare: %v (%v)", fi, err)
	}
}
