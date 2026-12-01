//go:build linux

package agentcore

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

func runRealNginxDefaultLayout(t *testing.T, mgr *nginxManager, env *realNginxEnv, index string) {
	t.Helper()
	pointer := filepath.Join(realNginxConfD, "saopanel.conf")
	info := scanNginxConfig(env.original)
	if coveringInclude(info.RootInclude, pointer, realNginxConfPath, "") != "" ||
		coveringInclude(info.IncludePath, pointer, realNginxConfPath, "") == "" {
		t.Skip("the container's nginx.conf does not read conf.d/*.conf inside http{}; run in nginx:alpine")
	}
	plan := realNginxDryRun(t, mgr)
	if plan.SymlinkPath != pointer || !plan.HostInclude || plan.BackupTarget != "" {
		t.Fatalf("plan = %+v", plan)
	}
	if strings.Contains(plan.Diff, realNginxConfPath) {
		t.Fatalf("diff edits the host config although conf.d is already included: %s", plan.Diff)
	}
	assertRealNginxDetectManaged(t, mgr, false)
	realNginxApply(t, mgr, plan)
	assertRealNginxAdopted(t, plan, filepath.Join(env.root, "state", "site-conf", "e2e.conf"))
	if got := realNginxReadConf(t); string(got) != string(env.original) {
		t.Fatal("nginx.conf changed although conf.d was already included")
	}
	if _, err := os.Stat(mgr.backupRoot); !os.IsNotExist(err) {
		t.Fatalf("a host config that needed no edit was backed up: %v", err)
	}
	assertRealNginxHTTP(t, realNginxSiteURL, index)
	assertRealNginxAdoptedAgain(t, mgr)
}

func runRealNginxInsertLayout(t *testing.T, mgr *nginxManager, env *realNginxEnv, index string) {
	t.Helper()
	stripped := realNginxStripConfD(t, env.original)
	pointer := filepath.Join(realNginxConfD, "saopanel.conf")
	strippedInfo := scanNginxConfig(stripped)
	if !strippedInfo.HTTP || coveringInclude(strippedInfo.IncludePath, pointer, realNginxConfPath, "") != "" {
		t.Fatal("the stripped config does not model a host without a conf.d include")
	}
	realNginxWriteConf(t, stripped)
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
	plan := realNginxDryRun(t, mgr)
	if plan.HostInclude || plan.SymlinkPath != pointer || plan.BackupTarget == "" ||
		!strings.Contains(plan.Diff, "include "+realNginxConfD+"/*.conf;") {
		t.Fatalf("plan = %+v", plan)
	}
	assertRealNginxDetectManaged(t, mgr, false)
	realNginxApply(t, mgr, plan)
	after := scanNginxConfig(realNginxReadConf(t))
	if coveringInclude(after.IncludePath, pointer, realNginxConfPath, "") == "" {
		t.Fatalf("conf.d include was not inserted into http{}: %+v", after)
	}
	if coveringInclude(after.RootInclude, pointer, realNginxConfPath, "") != "" {
		t.Fatalf("conf.d include was inserted into the root context: %+v", after)
	}
	assertRealNginxAdopted(t, plan, filepath.Join(env.root, "state", "site-conf", "e2e.conf"))
	assertRealNginxHTTP(t, realNginxSiteURL, index)
	assertRealNginxAdoptedAgain(t, mgr)
}

func runRealNginxAlpineLayout(t *testing.T, mgr *nginxManager, env *realNginxEnv, index string) {
	t.Helper()
	// The package ships no conf.d content at all. The image's conf.d directory
	// itself cannot be moved aside (overlayfs refuses to rename a lower-layer
	// directory), so its default.conf is: read at root by the package layout,
	// the image's default server would fail nginx -t before the takeover even
	// starts.
	if err := os.Rename(filepath.Join(realNginxConfD, "default.conf"), realNginxConfDHidden); err != nil {
		t.Fatal(err)
	}
	realNginxMkdir(t, realNginxHTTPD)
	defaultConf := filepath.Join(realNginxHTTPD, "default.conf")
	if err := os.WriteFile(defaultConf, []byte(realAlpineDefaultConf), 0o644); err != nil {
		t.Fatal(err)
	}
	realNginxWriteConf(t, realNginxConfigFor(env.original, []byte(realAlpinePackageConf)))
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
	assertRealNginxStatus(t, realNginxPort80, http.StatusNotFound)
	pointer := filepath.Join(realNginxHTTPD, "saopanel.conf")
	plan := realNginxDryRun(t, mgr)
	if plan.SymlinkPath != pointer || !plan.HostInclude || plan.BackupTarget != "" {
		t.Fatalf("plan = %+v", plan)
	}
	if strings.Contains(plan.Diff, realNginxConfPath) {
		t.Fatalf("the alpine layout edited nginx.conf: %s", plan.Diff)
	}
	assertRealNginxDetectManaged(t, mgr, false)
	realNginxApply(t, mgr, plan)
	assertRealNginxAdopted(t, plan, filepath.Join(env.root, "state", "site-conf", "e2e.conf"))
	if _, err := os.Lstat(filepath.Join(realNginxConfD, "saopanel.conf")); !os.IsNotExist(err) {
		t.Fatalf("the pointer went into conf.d, which this host reads at root: %v", err)
	}
	assertRealNginxHTTP(t, realNginxSiteURL, index)
	assertRealNginxStatus(t, realNginxPort80, http.StatusNotFound)
	assertRealNginxAdoptedAgain(t, mgr)
}

func runRealNginxConflicts(t *testing.T, mgr *nginxManager, env *realNginxEnv) {
	t.Helper()
	stripped := realNginxStripConfD(t, env.original)
	realNginxWriteConf(t, stripped)
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
	// A foreign file already sits at the pointer.
	pointer := filepath.Join(realNginxConfD, "saopanel.conf")
	if err := os.WriteFile(pointer, []byte("# someone else's file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	assertRealNginxDetectManaged(t, mgr, false)
	_, err := mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if runtimeCode(err) != protocol.CodeNginxIncludeConflict {
		t.Fatalf("foreign pointer code = %s err=%v", runtimeCode(err), err)
	}
	if got := realNginxReadConf(t); string(got) != string(stripped) {
		t.Fatal("a refused dry-run changed nginx.conf")
	}
	if _, err := os.Lstat(env.body); !os.IsNotExist(err) {
		t.Fatalf("a refused dry-run wrote the body: %v", err)
	}
	if raw, err := os.ReadFile(pointer); err != nil || string(raw) != "# someone else's file\n" {
		t.Fatalf("foreign pointer changed: %q err=%v", raw, err)
	}
	if err := os.Remove(pointer); err != nil {
		t.Fatal(err)
	}
	// conf.d is read at root and http{} has no include directory to use.
	defaultConf := filepath.Join(realNginxConfD, "default.conf")
	if err := os.Rename(defaultConf, defaultConf+".e2e"); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.Rename(defaultConf+".e2e", defaultConf); err != nil {
			t.Fatal(err)
		}
	}()
	rootConf := []byte("pid /var/run/nginx.pid;\nevents {}\ninclude /etc/nginx/conf.d/*.conf;\n" +
		"http {\n    server { listen 80; }\n}\n")
	rootConf = realNginxConfigFor(env.original, rootConf)
	realNginxWriteConf(t, rootConf)
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
	_, err = mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if runtimeCode(err) != protocol.CodeNginxIncludeConflict || !strings.Contains(err.Error(), "root 上下文") {
		t.Fatalf("root conf.d code = %s err=%v", runtimeCode(err), err)
	}
	if got := realNginxReadConf(t); string(got) != string(rootConf) {
		t.Fatal("a refused dry-run changed nginx.conf")
	}
	if _, err := os.Lstat(env.body); !os.IsNotExist(err) {
		t.Fatalf("a refused dry-run wrote the body: %v", err)
	}
	if _, err := os.Lstat(pointer); !os.IsNotExist(err) {
		t.Fatalf("a refused dry-run wrote the pointer %s: %v", pointer, err)
	}
	assertRealNginxAnswers(t, realNginxPort80)
}

func runRealNginxRollback(t *testing.T, mgr *nginxManager, env *realNginxEnv, index string) {
	t.Helper()
	stripped := realNginxStripConfD(t, env.original)
	realNginxWriteConf(t, stripped)
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
	// A site file nginx refuses: the takeover's nginx -t must fail for real.
	broken := filepath.Join(env.root, "state", "site-conf", "broken.conf")
	if err := os.WriteFile(broken, []byte("server { listen 18082; bogus_directive on; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := realNginxDryRun(t, mgr)
	master := realNginxMasterPID(t)
	res, err := mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: mgr.hostname,
	})
	if runtimeCode(err) != protocol.CodeNginxTestFailed || !res.RolledBack || res.State != "failed" ||
		!strings.Contains(res.TestOutput, "unknown directive") {
		t.Fatalf("res = %+v err=%v", res, err)
	}
	if got := realNginxReadConf(t); string(got) != string(stripped) {
		t.Fatal("nginx.conf was not restored after the real nginx -t failure")
	}
	if _, err := os.Lstat(plan.SymlinkPath); !os.IsNotExist(err) {
		t.Fatalf("pointer %s was left behind", plan.SymlinkPath)
	}
	if _, err := os.Lstat(env.body); !os.IsNotExist(err) {
		t.Fatal("body was left behind")
	}
	assertRealNginxDetectManaged(t, mgr, false)
	realNginxRun(t, "-t")
	if got := realNginxMasterPID(t); got != master {
		t.Fatalf("nginx master changed across the rollback: pid %d -> %d", master, got)
	}
	if resp, err := (&http.Client{Timeout: time.Second}).Get(realNginxSiteURL); err == nil {
		resp.Body.Close()
		t.Fatal("the site was served although the takeover was rolled back")
	}
	// Fixing the site makes a fresh plan succeed: the rollback left no residue.
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	plan = realNginxDryRun(t, mgr)
	realNginxApply(t, mgr, plan)
	assertRealNginxAdopted(t, plan, filepath.Join(env.root, "state", "site-conf", "e2e.conf"))
	assertRealNginxHTTP(t, realNginxSiteURL, index)
}
