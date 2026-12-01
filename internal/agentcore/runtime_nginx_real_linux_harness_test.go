//go:build linux

package agentcore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

// realNginxReadConf returns the host nginx.conf.
func realNginxReadConf(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(realNginxConfPath)
	if err != nil || len(raw) == 0 {
		t.Fatalf("read %s: %v", realNginxConfPath, err)
	}
	return raw
}

func realNginxWriteConf(t *testing.T, raw []byte) {
	t.Helper()
	if err := os.WriteFile(realNginxConfPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// realNginxConfigFor keeps the image's pid directive in a hand-written test
// config. nginx treats a changed pid path as a rename on reload: it creates
// the new file and deletes the old one, and /var/run is /run, so the pid
// file would disappear and every later "nginx -s reload" would lose the
// master.
func realNginxConfigFor(original, conf []byte) []byte {
	pidLine := ""
	for _, line := range strings.Split(string(original), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "pid") {
			pidLine = line
			break
		}
	}
	if pidLine == "" {
		return conf
	}
	var out []string
	for _, line := range strings.Split(string(conf), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "pid") {
			out = append(out, pidLine)
			continue
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n"))
}

// realNginxRun runs the real nginx binary and fails the test on a non-zero exit.
func realNginxRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(realNginxBin, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("nginx %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// realNginxReset returns the container to the image's state: conf.d is put
// back, nginx.conf is restored, pointers and the body are removed, and the
// running master is reloaded onto that config.
func realNginxReset(t *testing.T, env *realNginxEnv) {
	t.Helper()
	if _, err := os.Stat(realNginxConfDHidden); err == nil {
		if err := os.Rename(realNginxConfDHidden, filepath.Join(realNginxConfD, "default.conf")); err != nil {
			t.Fatal(err)
		}
	}
	realNginxWriteConf(t, env.original)
	for _, path := range []string{
		filepath.Join(realNginxConfD, "saopanel.conf"),
		filepath.Join(realNginxHTTPD, "saopanel.conf"),
		filepath.Join(realNginxHTTPD, "default.conf"),
		env.body,
		filepath.Join(env.root, "state", "site-conf", "broken.conf"),
	} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	realNginxRun(t, "-t")
	realNginxRun(t, "-s", "reload")
}

// realNginxStripConfD removes the image's conf.d include, the "host that never
// had a conf.d convention" layout.
func realNginxStripConfD(t *testing.T, original []byte) []byte {
	t.Helper()
	var out []string
	for _, line := range strings.Split(string(original), "\n") {
		if strings.Contains(line, realNginxConfD+"/") {
			continue
		}
		out = append(out, line)
	}
	return []byte(strings.Join(out, "\n"))
}

func realNginxDryRun(t *testing.T, mgr *nginxManager) protocol.NginxAdoptResult {
	t.Helper()
	plan, err := mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Changed || plan.State != "pending" || plan.PlanToken == "" {
		t.Fatalf("plan = %+v", plan)
	}
	return plan
}

func realNginxApply(t *testing.T, mgr *nginxManager, plan protocol.NginxAdoptResult) protocol.NginxAdoptResult {
	t.Helper()
	applied, err := mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: mgr.hostname,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied || !applied.Reloaded || applied.State != "adopted" {
		t.Fatalf("apply = %+v", applied)
	}
	return applied
}

// assertRealNginxAdopted proves the pointer is read inside http{} by the real
// binary: the symlink target, a valid nginx -t, and nginx -T listing the site
// file as parsed configuration.
func assertRealNginxAdopted(t *testing.T, plan protocol.NginxAdoptResult, siteConf string) {
	t.Helper()
	body, err := os.ReadFile(plan.IncludePath)
	if err != nil || !strings.Contains(string(body), "state/site-conf/*.conf") {
		t.Fatalf("body = %q err=%v", body, err)
	}
	target, err := os.Readlink(plan.SymlinkPath)
	if err != nil || target != plan.IncludePath {
		t.Fatalf("symlink %s = %q err=%v", plan.SymlinkPath, target, err)
	}
	info := scanNginxConfig(realNginxReadConf(t))
	if coveringInclude(info.IncludePath, plan.SymlinkPath, realNginxConfPath, "") == "" {
		t.Fatalf("the pointer %s is not read inside http{}: %+v", plan.SymlinkPath, info)
	}
	if out := realNginxRun(t, "-T"); !strings.Contains(out, "configuration file "+siteConf+":") {
		t.Fatalf("nginx -T did not list %s as parsed configuration", siteConf)
	}
}

func assertRealNginxAdoptedAgain(t *testing.T, mgr *nginxManager) {
	t.Helper()
	again, err := mgr.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if again.Changed || again.State != "adopted" || again.BackupTarget != "" {
		t.Fatalf("second dry-run = %+v", again)
	}
	assertRealNginxDetectManaged(t, mgr, true)
}

// assertRealNginxDetectManaged checks the runtime list's view of the host
// nginx against the real filesystem: it must not offer a second adoption
// once the pointer is in place, and must not claim management before.
func assertRealNginxDetectManaged(t *testing.T, mgr *nginxManager, want bool) {
	t.Helper()
	detector := &runtimeDetector{
		root: mgr.root, runner: mgr.runner,
		siteConfDir: mgr.siteConfDir, includePath: mgr.includePath,
		nginxPointers: nginxPointerPaths(),
	}
	got := detector.detectOne(context.Background(), nginxRuntimeSpec(paths.Under(mgr.root)), "")
	if got.ManagedByPanel != want || !got.Available || got.Version == "" {
		t.Fatalf("runtime.detect managed=%v (want %v): %+v", got.ManagedByPanel, want, got)
	}
}

func assertRealNginxHTTP(t *testing.T, url, index string) {
	t.Helper()
	var last error
	for i := 0; i < 20; i++ {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(url)
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr == nil && resp.StatusCode == http.StatusOK &&
				strings.Contains(string(body), "real-nginx-e2e") {
				return
			}
			last = fmt.Errorf("status=%d body=%q read=%v", resp.StatusCode, body, readErr)
		} else {
			last = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("nginx site did not answer: %v\n%s", last, realNginxPermChain(index))
}

// assertRealNginxStatus waits for a reload and checks the status code of a
// host-level URL (the image's or the package's default site).
func assertRealNginxStatus(t *testing.T, url string, want int) {
	t.Helper()
	var last error
	for i := 0; i < 20; i++ {
		resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == want {
				return
			}
			last = fmt.Errorf("status=%d want=%d", resp.StatusCode, want)
		} else {
			last = err
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s: %v", url, last)
}

// assertRealNginxAnswers waits for any HTTP answer at all, whatever the status.
func assertRealNginxAnswers(t *testing.T, url string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	var last error
	for i := 0; i < 20; i++ {
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			return
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s does not answer: %v", url, last)
}

// realNginxMasterPID reads the running master's pid and proves it is alive.
func realNginxMasterPID(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile("/var/run/nginx.pid")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		t.Fatalf("nginx pid file = %q err=%v", raw, err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("nginx master %d is not running: %v", pid, err)
	}
	return pid
}
