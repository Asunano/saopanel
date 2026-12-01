package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// alpinePackageNginxConf is alpine 3.20's nginx 1.26.3 package config with the
// comments dropped: conf.d/*.conf is read in the root context, http.d/*.conf
// inside http{}. The official nginx:alpine image (nginx.org build) is a
// different layout, which is why this one has to be its own case.
const alpinePackageNginxConf = `user nginx;
worker_processes auto;
pcre_jit on;
error_log /var/log/nginx/error.log warn;
include /etc/nginx/modules/*.conf;
include /etc/nginx/conf.d/*.conf;
events {
	worker_connections 1024;
}
http {
	include /etc/nginx/mime.types;
	default_type application/octet-stream;
	map $http_upgrade $connection_upgrade {
		default upgrade;
		'' close;
	}
	access_log /var/log/nginx/access.log main;
	include /etc/nginx/http.d/*.conf;
}
`

func TestScanNginxConfigClassifiesIncludesByContext(t *testing.T) {
	info := scanNginxConfig([]byte(alpinePackageNginxConf))
	if !info.HTTP {
		t.Fatal("http block not found")
	}
	if got := strings.Join(info.RootInclude, ","); got != "/etc/nginx/modules/*.conf,/etc/nginx/conf.d/*.conf" {
		t.Fatalf("root includes = %q", got)
	}
	if got := strings.Join(info.IncludePath, ","); got != "/etc/nginx/mime.types,/etc/nginx/http.d/*.conf" {
		t.Fatalf("http includes = %q", got)
	}
	if info.HTTPBrace <= 0 || alpinePackageNginxConf[info.HTTPBrace] != '{' {
		t.Fatalf("http brace = %d", info.HTTPBrace)
	}
	// events{} is not http{}; an include after http{} closes is root context.
	info = scanNginxConfig([]byte(
		"events { include /etc/nginx/events.conf; }\nhttp { server { listen 80; } }\ninclude /etc/nginx/after.conf;\n"))
	if len(info.IncludePath) != 0 || strings.Join(info.RootInclude, ",") != "/etc/nginx/after.conf" {
		t.Fatalf("misattributed includes: %+v", info)
	}
	// A quoted string is one token; its braces are not structure.
	info = scanNginxConfig([]byte(
		"http { log_format main 'a { b'; include /etc/nginx/http.d/*.conf; }\n"))
	if len(info.IncludePath) != 1 || info.IncludePath[0] != "/etc/nginx/http.d/*.conf" {
		t.Fatalf("quoted brace confused the scanner: %+v", info)
	}
	if info := scanNginxConfig([]byte("events {}\n")); info.HTTP {
		t.Fatalf("a config without http{} reported one: %+v", info)
	}
}

func writeNginxFixtureConf(t *testing.T, f *nginxFixture, text string) {
	t.Helper()
	if err := os.WriteFile(f.confPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Debian-style host: conf.d/*.conf is already read inside http{}, so the
// pointer goes to conf.d and nginx.conf is not touched at all.
func TestNginxPlanLeavesHostConfigWhenConfDIsIncludedInHTTP(t *testing.T) {
	f := newNginxFixture(t)
	writeNginxFixtureConf(t, f, "pid /run/nginx.pid;\nevents {}\nhttp {\n    include "+
		filepath.ToSlash(filepath.Join(f.confD, "*.conf"))+";\n    server { listen 80; }\n}\n")
	before, _ := os.ReadFile(f.confPath)
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Changed || !plan.HostInclude || plan.BackupTarget != "" || plan.SymlinkPath != f.symlink {
		t.Fatalf("plan = %+v", plan)
	}
	if strings.Contains(plan.Diff, f.confPath) {
		t.Fatalf("diff edits the host config although conf.d is already included: %s", plan.Diff)
	}
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if err != nil || !res.Applied || !res.Reloaded {
		t.Fatalf("apply = %+v err=%v", res, err)
	}
	after, _ := os.ReadFile(f.confPath)
	if string(after) != string(before) {
		t.Fatalf("nginx.conf changed although conf.d was already included:\n%s", after)
	}
	if _, err := os.Stat(f.backupRoot); !os.IsNotExist(err) {
		t.Fatalf("a host config that needed no edit was backed up: %v", err)
	}
	target, err := os.Readlink(f.symlink)
	if err != nil || target != f.include {
		t.Fatalf("symlink = %q err=%v", target, err)
	}
	if !hasRuntimeCall(f.runner, "-t") || !hasRuntimeCall(f.runner, "-s", "reload") {
		t.Fatalf("calls = %+v", f.runner.calls)
	}
}

// Alpine package host: conf.d is read in the ROOT context and http.d/*.conf
// inside http{}. A pointer in conf.d would evaluate the site files at root
// and fail nginx -t ("server directive is not allowed here"), so the pointer
// goes to http.d and nginx.conf is left alone.
func TestNginxPlanPointsAtHTTPIncludeDirWhenConfDIsReadAtRoot(t *testing.T) {
	f := newNginxFixture(t)
	httpD := filepath.Join(filepath.Dir(f.confPath), "http.d")
	if err := os.Mkdir(httpD, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNginxFixtureConf(t, f, "pid /run/nginx.pid;\ninclude "+
		filepath.ToSlash(filepath.Join(f.confD, "*.conf"))+";\nevents {}\nhttp {\n    include "+
		filepath.ToSlash(filepath.Join(httpD, "*.conf"))+";\n    server { listen 80; }\n}\n")
	before, _ := os.ReadFile(f.confPath)
	plan, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	pointer := filepath.Join(httpD, "saopanel.conf")
	if !plan.Changed || !plan.HostInclude || plan.BackupTarget != "" || plan.SymlinkPath != pointer {
		t.Fatalf("plan = %+v", plan)
	}
	if strings.Contains(plan.Diff, f.confPath) || !strings.Contains(plan.Diff, "symlink "+pointer+" -> "+f.include) {
		t.Fatalf("diff = %s", plan.Diff)
	}
	res, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{
		PlanToken: plan.PlanToken, Confirm: "test-host",
	})
	if err != nil || !res.Applied || !res.Reloaded || res.State != "adopted" {
		t.Fatalf("apply = %+v err=%v", res, err)
	}
	after, _ := os.ReadFile(f.confPath)
	if string(after) != string(before) {
		t.Fatalf("nginx.conf changed on a host with an http-level include directory:\n%s", after)
	}
	target, err := os.Readlink(pointer)
	if err != nil || target != f.include {
		t.Fatalf("symlink = %q err=%v", target, err)
	}
	if _, err := os.Stat(f.confD); !os.IsNotExist(err) {
		t.Fatalf("conf.d was created on a host that reads it at root: %v", err)
	}
	if _, err := os.Stat(f.backupRoot); !os.IsNotExist(err) {
		t.Fatalf("a host config that needed no edit was backed up: %v", err)
	}
	again, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if err != nil || again.Changed || again.State != "adopted" {
		t.Fatalf("second dry-run = %+v err=%v", again, err)
	}
}

// conf.d is read at root and http{} has no include directory at all: the
// pointer has nowhere legal to go, so the plan refuses before writing.
func TestNginxPlanRejectsConfDReadAtRootWithoutHTTPIncludeDir(t *testing.T) {
	f := newNginxFixture(t)
	writeNginxFixtureConf(t, f, "pid /run/nginx.pid;\ninclude "+
		filepath.ToSlash(filepath.Join(f.confD, "*.conf"))+";\nevents {}\nhttp {\n    server { listen 80; }\n}\n")
	before, _ := os.ReadFile(f.confPath)
	_, err := f.manager.Adopt(context.Background(), protocol.NginxAdoptRequest{DryRun: true})
	if runtimeCode(err) != protocol.CodeNginxIncludeConflict || !strings.Contains(err.Error(), "root 上下文") {
		t.Fatalf("code = %s err=%v", runtimeCode(err), err)
	}
	after, _ := os.ReadFile(f.confPath)
	if string(after) != string(before) {
		t.Fatal("a refused dry-run changed nginx.conf")
	}
	if _, err := os.Lstat(f.include); !os.IsNotExist(err) {
		t.Fatalf("a refused dry-run wrote the body: %v", err)
	}
	if _, err := os.Lstat(f.confD); !os.IsNotExist(err) {
		t.Fatalf("a refused dry-run created conf.d: %v", err)
	}
	if len(f.runner.calls) != 1 || len(f.runner.calls[0].args) != 1 || f.runner.calls[0].args[0] != "-V" {
		t.Fatalf("a refused dry-run ran more than the version probe: %+v", f.runner.calls)
	}
}

func TestIncludePatternDirResolvesRelativePatterns(t *testing.T) {
	if dir, ok := includePatternDir("/etc/nginx/http.d/*.conf", "/etc/nginx/nginx.conf", ""); !ok || dir != "/etc/nginx/http.d" {
		t.Fatalf("absolute = %q %v", dir, ok)
	}
	if dir, ok := includePatternDir("conf.d/*.conf", "/etc/nginx/nginx.conf", "/etc/nginx"); !ok || dir != "/etc/nginx/conf.d" {
		t.Fatalf("relative with prefix = %q %v", dir, ok)
	}
	if dir, ok := includePatternDir("conf.d/*.conf", "/etc/nginx/nginx.conf", ""); !ok || dir != "/etc/nginx/conf.d" {
		t.Fatalf("relative without prefix = %q %v", dir, ok)
	}
	if _, ok := includePatternDir("", "/etc/nginx/nginx.conf", ""); ok {
		t.Fatal("an empty pattern resolved")
	}
}
