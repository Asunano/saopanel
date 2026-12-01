//go:build linux

package agentcore

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const realNginxE2EEnv = "SAOPANEL_REAL_NGINX_E2E"

const (
	realNginxBin         = "/usr/sbin/nginx"
	realNginxConfPath    = "/etc/nginx/nginx.conf"
	realNginxConfD       = "/etc/nginx/conf.d"
	realNginxConfDHidden = "/etc/nginx/conf.d/default.conf.e2e"
	realNginxHTTPD       = "/etc/nginx/http.d"
	realNginxSiteURL     = "http://127.0.0.1:18080/"
	realNginxPort80      = "http://127.0.0.1:80/"
)

// realAlpinePackageConf mirrors alpine 3.20's nginx package (1.26.3,
// --conf-path=/etc/nginx/nginx.conf): conf.d/*.conf is read in the ROOT
// context and only http.d/*.conf inside http{}. The pid line is replaced with
// the image's own before the config is written (see realNginxConfigFor).
const realAlpinePackageConf = `user nginx;
worker_processes auto;
pcre_jit on;
error_log /var/log/nginx/error.log warn;
pid /var/run/nginx.pid;
# Includes files with directives to load dynamic modules.
include /etc/nginx/modules/*.conf;
# Include files with config snippets into the root context.
include /etc/nginx/conf.d/*.conf;
events {
	worker_connections 1024;
}
http {
	include /etc/nginx/mime.types;
	default_type application/octet-stream;
	server_tokens off;
	access_log /var/log/nginx/access.log;
	# Includes virtual hosts configs.
	include /etc/nginx/http.d/*.conf;
}
`

// realAlpineDefaultConf is the package's http.d/default.conf.
const realAlpineDefaultConf = `server {
	listen 80 default_server;
	listen [::]:80 default_server;
	location / {
		return 404;
	}
	location = /404.html {
		internal;
	}
}
`

// TestRealLinuxNginxTakeoverE2E drives the real takeover against a running
// nginx in a disposable nginx:alpine container, through every host layout the
// pointer placement has to tell apart:
//
//   - the image's own config: conf.d/*.conf is already read inside http{};
//   - the same config with that include removed: conf.d is inserted into http{};
//   - the Alpine package layout (apk add nginx): conf.d/*.conf is read in the
//     root context and only http.d/*.conf inside http{}, so the pointer goes to
//     http.d and nginx.conf is left alone;
//   - conflicts (a foreign file at the pointer; conf.d at root with no http{}
//     include directory) refuse without writing anything;
//   - a real nginx -t failure rolls everything back and reloads the old config.
//
// Between scenarios the host config is restored and reloaded, so every one
// starts from the image's pristine state.
func TestRealLinuxNginxTakeoverE2E(t *testing.T) {
	if os.Getenv(realNginxE2EEnv) != "1" {
		t.Skip("set " + realNginxE2EEnv + "=1 in a disposable Linux nginx container")
	}
	if os.Geteuid() != 0 {
		t.Fatal("real nginx E2E must run as root in a disposable container")
	}
	env := &realNginxEnv{original: realNginxReadConf(t)}
	env.root = realNginxRoot(t)
	env.body = filepath.Join(env.root, "etc", "nginx", "saopanel.conf")
	index := writeRealNginxSite(t, env.root)
	assertRealNginxTraversable(t, index)
	mgr := newNginxManager(Options{
		Root: env.root,
		Site: SiteOptions{ConfDir: filepath.Join(env.root, "state", "site-conf")},
	})
	t.Cleanup(func() { realNginxReset(t, env) })
	t.Run("http-level conf.d include is reused", func(t *testing.T) {
		realNginxReset(t, env)
		runRealNginxDefaultLayout(t, mgr, env, index)
	})
	t.Run("missing conf.d include is inserted into http", func(t *testing.T) {
		realNginxReset(t, env)
		runRealNginxInsertLayout(t, mgr, env, index)
	})
	t.Run("alpine package layout points at http.d", func(t *testing.T) {
		realNginxReset(t, env)
		runRealNginxAlpineLayout(t, mgr, env, index)
	})
	t.Run("conflicts refuse without writing", func(t *testing.T) {
		realNginxReset(t, env)
		runRealNginxConflicts(t, mgr, env)
	})
	t.Run("real nginx -t failure rolls back", func(t *testing.T) {
		realNginxReset(t, env)
		runRealNginxRollback(t, mgr, env, index)
	})
}

type realNginxEnv struct {
	root     string
	body     string
	original []byte
}

// realNginxRoot returns a disposable root created directly under /tmp.
// t.TempDir() cannot be used here: it creates a 0700 parent directory
// ($TMPDIR/<TestName><random>/) and the unprivileged nginx worker must be
// able to traverse every component of the site path, otherwise the site
// answers 403 even though the takeover itself succeeded.
func realNginxRoot(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "saopanel-nginx-e2e-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return root
}

// realNginxMkdir creates dir world-traversable regardless of the umask.
func realNginxMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeRealNginxSite(t *testing.T, root string) string {
	t.Helper()
	siteDir := filepath.Join(root, "state", "site-conf")
	webDir := filepath.Join(root, "www", "e2e")
	index := filepath.Join(webDir, "index.html")
	for _, dir := range []string{
		root, filepath.Join(root, "state"), siteDir, filepath.Join(root, "www"), webDir,
	} {
		realNginxMkdir(t, dir)
	}
	if err := os.WriteFile(index, []byte("real-nginx-e2e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	conf := fmt.Sprintf("server {\n    listen 18080 default_server;\n    server_name _;\n    root %s;\n    index index.html;\n    location / { }\n}\n", webDir)
	if err := os.WriteFile(filepath.Join(siteDir, "e2e.conf"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	return index
}

// assertRealNginxTraversable guards the test's own setup: every component
// of the site path must be world-traversable, otherwise the nginx worker
// process returns 403 no matter what the takeover did.
func assertRealNginxTraversable(t *testing.T, file string) {
	t.Helper()
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o004 == 0 {
		t.Fatalf("site file %s is not world-readable (%v)\n%s",
			file, info.Mode().Perm(), realNginxPermChain(file))
	}
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("site path component %s: %v", dir, err)
		}
		if info.Mode().Perm()&0o001 == 0 {
			t.Fatalf("site path component %s is not world-traversable (%v)\n%s",
				dir, info.Mode().Perm(), realNginxPermChain(file))
		}
		if filepath.Dir(dir) == dir {
			return
		}
	}
}

func realNginxPermChain(file string) string {
	var b strings.Builder
	for path := file; ; path = filepath.Dir(path) {
		if info, err := os.Stat(path); err == nil {
			fmt.Fprintf(&b, "%v %s\n", info.Mode().Perm(), path)
		} else {
			fmt.Fprintf(&b, "stat %s: %v\n", path, err)
		}
		if filepath.Dir(path) == path {
			return b.String()
		}
	}
}
