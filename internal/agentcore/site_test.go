package agentcore

// The agent's half of M3 S1, with a fake nginx: the rollback, the include
// pointer, and the promise that a delete never touches the web root.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeNginx records every call and fails the ones a test asks it to.
type fakeNginx struct {
	calls    [][]string
	bins     []string
	failTest int // -1 always, 0 never, n the first n -t calls
	reload   error
	tRuns    int
}

func (f *fakeNginx) run(_ context.Context, bin string, args []string, _ io.Writer) error {
	f.calls = append(f.calls, args)
	f.bins = append(f.bins, bin)
	if len(args) == 1 && args[0] == "-t" {
		f.tRuns++
		if f.failTest < 0 || f.tRuns <= f.failTest {
			return errors.New("nginx: [emerg] invalid directive")
		}
	}
	if len(args) == 2 && args[0] == "-s" && f.reload != nil {
		return f.reload
	}
	return nil
}

func (f *fakeNginx) reloaded() bool {
	for _, c := range f.calls {
		if len(c) == 2 && c[0] == "-s" && c[1] == "reload" {
			return true
		}
	}
	return false
}

// noServiceUser is what a machine without the panel installed answers. Tests
// that assert nginx's own argv want it, so the result does not depend on whether
// the box that runs the tests happens to have a saopanel account.
func noServiceUser(string) (*user.User, error) {
	return nil, errors.New("user: unknown user")
}

// newTestSite builds a manager pointed at temp directories, with a real
// executable on disk so nginxBin's check passes without a PATH lookup.
func newTestSite(t *testing.T) (*SiteManager, *fakeNginx, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "nginx-bin")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fake := &fakeNginx{}
	m := NewSiteManager(SiteOptions{
		NginxBin:    bin,
		ConfDir:     filepath.Join(dir, "site-conf"),
		IncludePath: filepath.Join(dir, "nginx", "conf.d", "saopanel.conf"),
		WebRoot:     filepath.Join(dir, "www"),
		LogDir:      filepath.Join(dir, "logs"),
		// The trash is under the temp directory too: the default is a real
		// path under /var, and a test must never write there.
		TrashDir: filepath.Join(dir, "site-trash"),
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.run = fake.run
	m.lookupUser = noServiceUser
	return m, fake, dir
}

func TestApplyWritesTheFileAndReloads(t *testing.T) {
	m, fake, dir := newTestSite(t)
	root := filepath.Join(dir, "www", "blog")
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server {\n    listen 80;\n}\n", Root: root})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	conf, err := os.ReadFile(filepath.Join(m.opts.ConfDir, "blog.conf"))
	if err != nil {
		t.Fatalf("site file: %v", err)
	}
	if !strings.Contains(string(conf), "listen 80;") {
		t.Fatalf("file = %q", conf)
	}
	if !fake.reloaded() {
		t.Fatalf("nginx was not reloaded: %v", fake.calls)
	}
	// The include pointer is the one file this feature puts under /etc/nginx.
	inc, err := os.ReadFile(m.opts.IncludePath)
	if err != nil {
		t.Fatalf("include pointer: %v", err)
	}
	if !strings.Contains(string(inc), "include "+m.opts.ConfDir+"/*.conf;") {
		t.Fatalf("include = %q", inc)
	}
	// A brand-new root gets a placeholder index.html: an empty root answers
	// 403, which reads as "the panel broke" to whoever just clicked create.
	index, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil {
		t.Fatalf("index.html: %v", err)
	}
	if !strings.Contains(string(index), "blog") {
		t.Fatalf("index.html = %q", index)
	}
	if _, err := os.Stat(m.opts.LogDir); err != nil {
		t.Fatalf("log dir: %v", err)
	}
}

// TestApplyRefusesToClobberAForeignInclude: the agent is root; replacing a file
// it did not write would silently disable someone else's sites.
func TestApplyRefusesToClobberAForeignInclude(t *testing.T) {
	m, fake, _ := newTestSite(t)
	if err := os.MkdirAll(filepath.Dir(m.opts.IncludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.opts.IncludePath, []byte("include /etc/nginx/sites-enabled/*;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 80; }\n"})
	if res.OK || res.Code != "include_conflict" {
		t.Fatalf("res = %+v, want include_conflict", res)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("nginx ran while the include was in conflict: %v", fake.calls)
	}
	if _, err := os.Stat(filepath.Join(m.opts.ConfDir, "blog.conf")); !os.IsNotExist(err) {
		t.Fatal("a site file was written despite the conflict")
	}
}

// TestApplyRollsBackABadConfig is the acceptance case: a broken file must leave
// the previous one serving.
func TestApplyRollsBackABadConfig(t *testing.T) {
	m, fake, _ := newTestSite(t)
	path := filepath.Join(m.opts.ConfDir, "blog.conf")
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	good := "server {\n    listen 80;\n    server_name old.example;\n}\n"
	if err := os.WriteFile(path, []byte(good), 0o644); err != nil {
		t.Fatal(err)
	}
	// The first -t sees the broken file and fails; the post-restore -t sees the
	// old one and passes. That is the whole point of the rollback.
	fake.failTest = 1
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog",
		Conf: "server {\n    listen 80;\n    server_name broken.example;\n}\n"})
	if res.OK || res.Code != "nginx_test_failed" {
		t.Fatalf("res = %+v, want nginx_test_failed", res)
	}
	if !res.Restored {
		t.Fatalf("the previous file was not restored: %+v", res)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != good {
		t.Fatalf("file after rollback = %q, want the old one", got)
	}
	if res.Backup == "" {
		t.Fatal("no backup was kept")
	}
	if _, err := os.Stat(res.Backup); err != nil {
		t.Fatalf("backup file: %v", err)
	}
}

// TestFailedFirstCreateLeavesNoFile: the rollback for a create is a delete.
func TestFailedFirstCreateLeavesNoFile(t *testing.T) {
	m, fake, _ := newTestSite(t)
	fake.failTest = 1
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 80; }\n"})
	if res.OK || !res.Restored {
		t.Fatalf("res = %+v", res)
	}
	if _, err := os.Stat(filepath.Join(m.opts.ConfDir, "blog.conf")); !os.IsNotExist(err) {
		t.Fatal("the refused file is still there")
	}
}

// TestRollbackInvalidIsNotSilent: when the restored file also fails -t, the
// operator has to know that the box is unhappy, not just that the save failed.
func TestRollbackInvalidIsNotSilent(t *testing.T) {
	m, fake, _ := newTestSite(t)
	path := filepath.Join(m.opts.ConfDir, "blog.conf")
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("server { listen 80; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.failTest = -1
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 8080; }\n"})
	if res.Code != "rollback_invalid" {
		t.Fatalf("code = %q, want rollback_invalid", res.Code)
	}
}

// TestReloadFailureAlsoRollsBack: -t passing and reload failing is the state
// where nginx still runs the old config; the file must match it.
func TestReloadFailureAlsoRollsBack(t *testing.T) {
	m, fake, _ := newTestSite(t)
	path := filepath.Join(m.opts.ConfDir, "blog.conf")
	if err := os.MkdirAll(m.opts.ConfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake.reload = errors.New("nginx: [error] invalid PID number")
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "new\n"})
	if res.OK || res.Code != "nginx_reload_failed" || !res.Restored {
		t.Fatalf("res = %+v", res)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "old\n" {
		t.Fatalf("file = %q", got)
	}
}

// TestDeleteKeepsTheWebRoot is the third acceptance case, and the reason the
// feature has no "remove directory" code path at all.
func TestDeleteKeepsTheWebRoot(t *testing.T) {
	m, fake, _ := newTestSite(t)
	root := filepath.Join(m.opts.WebRoot, "blog")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 80; }\n", Root: root}); !res.OK {
		t.Fatalf("apply: %+v", res)
	}
	if res := m.Delete(context.Background(), "blog"); !res.OK {
		t.Fatalf("delete: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(m.opts.ConfDir, "blog.conf")); !os.IsNotExist(err) {
		t.Fatal("the site file survived its delete")
	}
	body, err := os.ReadFile(filepath.Join(root, "index.html"))
	if err != nil || string(body) != "hello" {
		t.Fatalf("the web root was touched: %q %v", body, err)
	}
	if !fake.reloaded() {
		t.Fatal("nginx was not reloaded after the delete")
	}
}

// TestDeleteOfAMissingFileIsFine: the desired state is "no file", so a second
// delete answers ok instead of an error the page would have to explain.
func TestDeleteOfAMissingFileIsFine(t *testing.T) {
	m, _, _ := newTestSite(t)
	res := m.Delete(context.Background(), "ghost")
	if !res.OK {
		t.Fatalf("res = %+v", res)
	}
}

// TestApplyRejectsARootOutsideTheWebRoot: the panel validates too, but the agent
// is the last check before a root-owned mkdir.
func TestApplyRejectsARootOutsideTheWebRoot(t *testing.T) {
	m, fake, _ := newTestSite(t)
	for _, root := range []string{"/etc", "/etc/nginx", m.opts.WebRoot + "/../escape"} {
		res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server { listen 80; }\n", Root: root})
		if res.OK || res.Code != "args_invalid" {
			t.Fatalf("root %q: %+v", root, res)
		}
	}
	if len(fake.calls) != 0 {
		t.Fatalf("nginx ran for a rejected root: %v", fake.calls)
	}
}

// TestApplyRejectsABadID: the id becomes a filename, so it is a closed set.
func TestApplyRejectsABadID(t *testing.T) {
	m, _, _ := newTestSite(t)
	for _, id := range []string{"", "../etc", "Blog", "a/b", "bad_id", strings.Repeat("x", 254)} {
		res := m.Apply(context.Background(), SiteApplyRequest{ID: id, Conf: "server { listen 80; }\n"})
		if res.Code != "args_invalid" {
			t.Fatalf("id %q: %+v", id, res)
		}
	}
}

// TestReadReportsAMissingNginx: no nginx is a state the page shows, not a panic.
func TestReadReportsAMissingNginx(t *testing.T) {
	m, _, _ := newTestSite(t)
	m.opts.NginxBin = filepath.Join(t.TempDir(), "absent")
	res := m.Read(context.Background())
	if res.OK || res.Code != "nginx_missing" {
		t.Fatalf("res = %+v", res)
	}
}

// TestWebOwnerPrefersTheSiteAccount: the root we create belongs to the account
// that executes site code. A machine without that account falls back to the
// panel's account rather than failing the site; when neither exists the caller
// leaves the ownership alone.
func TestWebOwnerPrefersTheSiteAccount(t *testing.T) {
	m, _, _ := newTestSite(t)
	m.opts.WebUser = "www-php"
	m.opts.ServiceUser = "saopanel"
	accounts := map[string]*user.User{
		"www-php":  {Uid: "4242", Gid: "4242"},
		"saopanel": {Uid: "1000", Gid: "1000"},
	}
	m.lookupUser = func(name string) (*user.User, error) {
		if u, ok := accounts[name]; ok {
			return u, nil
		}
		return nil, errors.New("unknown user")
	}

	if got := m.webOwner(); got.uid != 4242 || got.gid != 4242 {
		t.Fatalf("web owner = %+v, want the site account", got)
	}
	delete(accounts, "www-php")
	if got := m.webOwner(); got.uid != 1000 {
		t.Fatalf("web owner = %+v, want the fallback to the service account", got)
	}
	m.lookupUser = noServiceUser
	if got := m.webOwner(); got.uid != -1 || got.gid != -1 {
		t.Fatalf("web owner = %+v, want no owner when neither account exists", got)
	}
}

// TestApplyMakesTheCreatedRootWritableByTheServingAccount: a root we create as
// root:root 0755 renders the page and refuses every upload. The serving account
// owns it, and the panel's account writes through the group, so both sides of
// "who may write this site" come from one chown and one mode.
func TestApplyMakesTheCreatedRootWritableByTheServingAccount(t *testing.T) {
	m, _, dir := newTestSite(t)
	m.lookupUser = func(name string) (*user.User, error) {
		return &user.User{Username: name, Uid: strconv.Itoa(os.Getuid()), Gid: strconv.Itoa(os.Getgid())}, nil
	}
	root := filepath.Join(dir, "www", "blog")
	res := m.Apply(context.Background(), SiteApplyRequest{ID: "blog", Conf: "server {\n    listen 80;\n}\n", Root: root})
	if !res.OK {
		t.Fatalf("apply failed: %+v", res)
	}
	fi, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := fi.Mode().Perm(); got != 0o770 {
		t.Fatalf("root mode = %04o, want 0770", got)
	}
	if fi.Mode()&os.ModeSetgid == 0 {
		t.Fatal("root lost its setgid bit: subdirectories would not inherit the group")
	}
}
