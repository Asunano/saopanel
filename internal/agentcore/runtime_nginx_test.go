package agentcore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestNginxPlanIsReadOnlyAndComplete(t *testing.T) {
	f := newNginxFixture(t)
	before, _ := os.ReadFile(f.confPath)
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed || res.State != "pending" || res.PlanToken == "" ||
		res.BackupTarget == "" || !strings.Contains(res.Diff, "conf.d/*.conf") {
		t.Fatalf("plan = %+v", res)
	}
	if _, err := os.Stat(f.include); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote the include body")
	}
	if _, err := os.Lstat(f.symlink); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote the symlink")
	}
	after, _ := os.ReadFile(f.confPath)
	if string(before) != string(after) {
		t.Fatal("dry-run changed nginx.conf")
	}
}

func TestNginxAdoptAppliesIdempotently(t *testing.T) {
	f := newNginxFixture(t)
	ctx := context.Background()
	plan, err := f.manager.Adopt(ctx, protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	applied, err := f.manager.Adopt(ctx, protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || !applied.Reloaded || applied.State != "adopted" {
		t.Fatalf("applied = %+v", applied)
	}
	body, err := os.ReadFile(f.include)
	if err != nil || !strings.Contains(string(body), "state/site-conf/*.conf") {
		t.Fatalf("body = %q err=%v", body, err)
	}
	target, err := os.Readlink(f.symlink)
	if err != nil || target != f.include {
		t.Fatalf("symlink = %q err=%v", target, err)
	}
	conf, _ := os.ReadFile(f.confPath)
	if !strings.Contains(string(conf), "include "+filepath.Join(f.confD, "*.conf")+";") {
		t.Fatalf("nginx.conf = %s", conf)
	}
	assertNginxBackup(t, f)
	if !hasRuntimeCall(f.runner, "-s", "reload") || !hasRuntimeCall(f.runner, "-t") {
		t.Fatalf("calls = %+v", f.runner.calls)
	}
	for _, call := range f.runner.calls {
		for _, arg := range call.args {
			if arg == "start" || arg == "stop" || arg == "restart" {
				t.Fatalf("forbidden nginx command: %+v", call)
			}
		}
	}
	assertNginxSecondPass(t, f)
}

func assertNginxBackup(t *testing.T, f *nginxFixture) {
	t.Helper()
	entries, err := os.ReadDir(f.backupRoot)
	if err != nil || len(entries) != 1 {
		t.Fatalf("backups = %v err=%v", entries, err)
	}
	dir := filepath.Join(f.backupRoot, entries[0].Name())
	info, _ := os.Stat(dir)
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("backup dir mode = %o", info.Mode().Perm())
	}
	conf, _ := os.Stat(filepath.Join(dir, "nginx.conf"))
	manifest, _ := os.Stat(filepath.Join(dir, "manifest.json"))
	if conf.Mode().Perm() != 0o600 || manifest.Mode().Perm() != 0o600 {
		t.Fatalf("backup file modes = %o/%o", conf.Mode().Perm(), manifest.Mode().Perm())
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "manifest.json")); !strings.Contains(string(raw), "sha_before") {
		t.Fatalf("manifest = %s", raw)
	}
}

func assertNginxSecondPass(t *testing.T, f *nginxFixture) {
	t.Helper()
	before := len(f.runner.calls)
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Changed || plan.State != "adopted" || plan.BackupTarget != "" {
		t.Fatalf("second plan = %+v", plan)
	}
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Changed || res.Applied || res.Reloaded {
		t.Fatalf("second apply = %+v", res)
	}
	for _, call := range f.runner.calls[before:] {
		if len(call.args) > 0 && (call.args[0] == "-t" || call.args[0] == "-s") {
			t.Fatalf("idempotent pass ran nginx command: %+v", call)
		}
	}
	entries, _ := os.ReadDir(f.backupRoot)
	if len(entries) != 1 {
		t.Fatalf("idempotent pass created a backup: %v", entries)
	}
}

func TestNginxApplyRollsBackOnTestFailure(t *testing.T) {
	f := newNginxFixture(t)
	original, _ := os.ReadFile(f.confPath)
	testRuns := 0
	baseFn := f.runner.fn
	f.runner.fn = func(name string, args []string) ([]byte, []byte, error) {
		if len(args) == 1 && args[0] == "-t" {
			testRuns++
			if testRuns == 1 {
				return nil, []byte("nginx: configuration file test failed"), errors.New("exit 1")
			}
		}
		return baseFn(name, args)
	}
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if runtimeCode(err) != protocol.CodeNginxTestFailed || !res.RolledBack {
		t.Fatalf("result = %+v err = %v", res, err)
	}
	restored, _ := os.ReadFile(f.confPath)
	if string(restored) != string(original) {
		t.Fatal("nginx.conf was not restored")
	}
	if _, err := os.Lstat(f.include); !os.IsNotExist(err) {
		t.Fatal("include body was not removed")
	}
	if _, err := os.Lstat(f.symlink); !os.IsNotExist(err) {
		t.Fatal("symlink was not removed")
	}
	if !hasRuntimeCall(f.runner, "-s", "reload") {
		t.Fatal("rollback did not reload nginx")
	}
}

func TestNginxApplyRollsBackOnReloadFailure(t *testing.T) {
	f := newNginxFixture(t)
	original, _ := os.ReadFile(f.confPath)
	baseFn := f.runner.fn
	failReload := true
	f.runner.fn = func(name string, args []string) ([]byte, []byte, error) {
		if len(args) == 2 && args[0] == "-s" && args[1] == "reload" && failReload {
			failReload = false
			return nil, []byte("reload failed"), errors.New("exit 1")
		}
		return baseFn(name, args)
	}
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if runtimeCode(err) != protocol.CodeNginxReloadFailed || !res.RolledBack || res.State != "failed" {
		t.Fatalf("result = %+v err = %v", res, err)
	}
	restored, _ := os.ReadFile(f.confPath)
	if string(restored) != string(original) {
		t.Fatal("nginx.conf was not restored after reload failure")
	}
	if _, err := os.Lstat(f.include); !os.IsNotExist(err) {
		t.Fatal("include body was not removed after reload failure")
	}
	if _, err := os.Lstat(f.symlink); !os.IsNotExist(err) {
		t.Fatal("symlink was not removed after reload failure")
	}
}

func TestNginxPlanRejectsPanelManagedInstall(t *testing.T) {
	f := newNginxFixture(t)
	current := filepath.Join(f.root, "apps", "nginx", "current")
	if err := os.MkdirAll(current, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if runtimeCode(err) != protocol.CodeNginxAlreadyManaged {
		t.Fatalf("managed code = %s err=%v", runtimeCode(err), err)
	}
}

func TestNginxApplyRejectsStalePlanAndWrongConfirm(t *testing.T) {
	f := newNginxFixture(t)
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "wrong-host",
	})
	if runtimeCode(err) != protocol.CodeTakeoverConfirmInvalid {
		t.Fatalf("confirm code = %s", runtimeCode(err))
	}
	if err := os.WriteFile(f.confPath, []byte("http { server { listen 81; } }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if runtimeCode(err) != protocol.CodeTakeoverPlanInvalid {
		t.Fatalf("stale code = %s err=%v", runtimeCode(err), err)
	}
}

func TestNginxPlanRejectsPlatformAndSymlinkConflict(t *testing.T) {
	f := newNginxFixture(t)
	f.manager.platform = "windows"
	if _, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true}); runtimeCode(err) != protocol.CodeTakeoverUnsupportedOS {
		t.Fatalf("platform code = %s", runtimeCode(err))
	}
	f.manager.platform = "linux"
	f.manager.euid = 1000
	if _, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true}); runtimeCode(err) != protocol.CodeTakeoverNotRoot {
		t.Fatalf("root code = %s", runtimeCode(err))
	}
	f.manager.euid = 0
	if err := os.MkdirAll(f.confD, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.symlink, []byte("not a symlink"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true}); runtimeCode(err) != protocol.CodeNginxIncludeConflict {
		t.Fatalf("symlink code = %s", runtimeCode(err))
	}
}

func hasRuntimeCall(r *fakeRuntimeRunner, args ...string) bool {
	for _, call := range r.calls {
		if len(call.args) != len(args) {
			continue
		}
		ok := true
		for i := range args {
			ok = ok && call.args[i] == args[i]
		}
		if ok {
			return true
		}
	}
	return false
}
