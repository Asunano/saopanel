package agentcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type runtimeCall struct {
	name string
	args []string
}

type fakeRuntimeRunner struct {
	calls    []runtimeCall
	lookPath map[string]string
	fn       func(name string, args []string) ([]byte, []byte, error)
	deadline time.Time
	hasLimit bool
}

func (f *fakeRuntimeRunner) LookPath(name string) (string, error) {
	if path, ok := f.lookPath[name]; ok {
		return path, nil
	}
	return "", errors.New("not found")
}

func (f *fakeRuntimeRunner) Run(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	f.calls = append(f.calls, runtimeCall{name: name, args: append([]string(nil), args...)})
	f.deadline, f.hasLimit = ctx.Deadline()
	if f.fn == nil {
		return nil, nil, nil
	}
	return f.fn(name, args)
}

type nginxFixture struct {
	manager    *nginxManager
	runner     *fakeRuntimeRunner
	root       string
	confPath   string
	confD      string
	symlink    string
	include    string
	backupRoot string
}

func newNginxFixture(t *testing.T) *nginxFixture {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "root")
	confPath := filepath.Join(base, "nginx.conf")
	confD := filepath.Join(base, "conf.d")
	includePath := filepath.Join(root, "etc", "nginx", "saopanel.conf")
	siteConf := filepath.Join(root, "state", "site-conf")
	backupRoot := filepath.Join(root, "state", "backups", "nginx")
	if err := os.MkdirAll(filepath.Dir(includePath), 0o755); err != nil {
		t.Fatal(err)
	}
	conf := "pid /run/nginx.pid;\nevents {}\nhttp {\n    server { listen 80; }\n}\n"
	if err := os.WriteFile(confPath, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		if len(args) == 1 && args[0] == "-V" {
			return nil, []byte(fmt.Sprintf(
				"nginx version: nginx/1.24.0\nconfigure arguments: --prefix=%s --conf-path=%s\n",
				base, confPath)), nil
		}
		return []byte("ok\n"), nil, nil
	}}
	manager := &nginxManager{
		root: root, hostname: "test-host", platform: "linux", euid: 0,
		runner: runner, now: func() time.Time {
			return time.Date(2026, 11, 30, 1, 2, 3, 456789000, time.UTC)
		},
		includePath: includePath, symlinkPath: filepath.Join(confD, "saopanel.conf"),
		confDDir: confD, siteConfDir: siteConf, backupRoot: backupRoot,
		binaryOverride: "/fake/nginx", plans: newNginxPlanStore(),
		applyMu: &sync.Mutex{},
	}
	return &nginxFixture{
		manager: manager, runner: runner, root: root, confPath: confPath,
		confD: confD, symlink: filepath.Join(confD, "saopanel.conf"),
		include: includePath, backupRoot: backupRoot,
	}
}

func runtimeCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}
