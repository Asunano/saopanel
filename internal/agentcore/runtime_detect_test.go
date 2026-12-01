package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

func TestRuntimeDetectUsesFixedCandidatesAndUnits(t *testing.T) {
	f := newRuntimeDetectFixture(t)
	out, err := f.detector.Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !out.Systemd || len(out.Runtimes) != 1 {
		t.Fatalf("detection = %+v", out)
	}
	got := out.Runtimes[0]
	// A panel-managed package is never probed: the version is the one its
	// build recorded, and the binary is the package's own entry point.
	if !got.Available || got.Binary != f.nginxBin || got.Version != "1.31.9" ||
		got.VersionCode != "managed" {
		t.Fatalf("nginx status = %+v", got)
	}
	for _, call := range f.runner.calls {
		if call.name == f.nginxBin {
			t.Fatalf("a managed package was executed: %+v", f.runner.calls)
		}
	}
	if !got.ManagedByPanel {
		t.Fatal("apps/nginx/current was not reported as managed")
	}
	if len(got.Units) != 1 || got.Units[0].ActiveState != "active" ||
		got.Units[0].LoadState != "loaded" {
		t.Fatalf("units = %+v", got.Units)
	}
	if len(got.ConfigPaths) != 1 || !got.ConfigPaths[0].Exists {
		t.Fatalf("config paths = %+v", got.ConfigPaths)
	}
}

type runtimeDetectFixture struct {
	detector *runtimeDetector
	runner   *fakeRuntimeRunner
	nginxBin string
}

func newRuntimeDetectFixture(t *testing.T) *runtimeDetectFixture {
	t.Helper()
	root := t.TempDir()
	current := filepath.Join(root, "apps", "nginx", "current")
	nginxBin := filepath.Join(current, "sbin", "nginx")
	if err := os.MkdirAll(filepath.Dir(nginxBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nginxBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePackageManifest(t, current, "nginx", "1.31.9")
	systemdDir := t.TempDir()
	configDir := filepath.Join(t.TempDir(), "nginx-conf")
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{
		lookPath: map[string]string{"systemctl": "/usr/bin/systemctl"},
		fn: func(name string, args []string) ([]byte, []byte, error) {
			switch {
			case name == "/usr/bin/systemctl":
				if strings.Join(args, " ") != "show -p ActiveState,LoadState,FragmentPath nginx.service" {
					t.Errorf("systemctl args = %v", args)
				}
				return []byte("ActiveState=active\nLoadState=loaded\nFragmentPath=/lib/systemd/system/nginx.service\n"), nil, nil
			default:
				t.Errorf("unexpected probe %s %v", name, args)
				return nil, nil, os.ErrNotExist
			}
		},
	}
	spec := nginxRuntimeSpec(paths.Under(root))
	spec.Binaries.Paths = []string{nginxBin}
	spec.Binaries.Names = nil
	spec.ConfigDirs = []string{configDir}
	detector := &runtimeDetector{
		root: root, runner: runner, systemdDir: systemdDir,
		specs: []runtimeSpec{spec},
	}
	return &runtimeDetectFixture{detector: detector, runner: runner, nginxBin: nginxBin}
}

// writePackageManifest writes what the app build leaves in a package.
func writePackageManifest(t *testing.T, current, id, version string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(current, "manifest.json"),
		[]byte(`{"id":"`+id+`","version":"`+version+`","build":"sao-r7","arch":"amd64","runtime":"alpine-rootfs"}`),
		0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeDetectReportsSystemdUnavailable(t *testing.T) {
	runner := &fakeRuntimeRunner{}
	detector := &runtimeDetector{
		root: t.TempDir(), runner: runner,
		systemdDir: filepath.Join(t.TempDir(), "missing"),
		specs:      []runtimeSpec{{Name: "redis"}},
	}
	out, err := detector.Detect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.Systemd || out.SystemdCode != protocol.CodeSystemdUnavailable {
		t.Fatalf("systemd result = %+v", out)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("systemd probe ran without systemd: %v", runner.calls)
	}
}

func TestRuntimeProbeOutputIsCapped(t *testing.T) {
	var buf cappedBuffer
	buf.limit = 4
	n, err := buf.Write([]byte("abcdef"))
	if err != nil || n != 6 || string(buf.Bytes()) != "abcd" {
		t.Fatalf("cap = %d %q %v", n, buf.Bytes(), err)
	}
	raw := runtimeOutput(make([]byte, runtimeOutputLimit+10), nil)
	if len(raw) != runtimeOutputLimit {
		t.Fatalf("runtimeOutput length = %d", len(raw))
	}
}

func TestNormalizeRuntimeVersion(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"nginx", "nginx version: nginx/1.24.0\nbuilt with OpenSSL\n", "nginx/1.24.0"},
		{"redis", "Redis server v=7.2.9 sha=00000000:0 malloc=libc bits=64\n", "Redis server v=7.2.9 sha=00000000:0 malloc=libc bits=64"},
		{"leading blank", "\r\nMariaDB 10.11.6\n", "MariaDB 10.11.6"},
		{"empty", "\n\r\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeRuntimeVersion([]byte(tc.raw)); got != tc.want {
				t.Fatalf("normalizeRuntimeVersion(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestAgentRootUsesInstallRootAndFallsBack(t *testing.T) {
	root := filepath.Clean("/tmp/panel-root")
	if got := agentRoot(Options{Root: root, DataDir: "/tmp/agent-state"}); got != root {
		t.Fatalf("root = %q", got)
	}
	state := filepath.Clean("/tmp/agent-state")
	if got := agentRoot(Options{DataDir: state}); got != state {
		t.Fatalf("fallback = %q", got)
	}
}

func TestRuntimeVersionProbeHasTwoSecondTimeout(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "redis-server")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		return []byte("Redis server v=7.2.9\n"), nil, nil
	}}
	detector := &runtimeDetector{root: root, runner: runner}
	version, code := detector.version(context.Background(), bin, []string{"--version"})
	if code != "" || !strings.Contains(version, "7.2.9") {
		t.Fatalf("version = %q code=%q", version, code)
	}
	if !runner.hasLimit || time.Until(runner.deadline) > runtimeProbeTimeout+100*time.Millisecond {
		t.Fatalf("probe deadline = %v (present=%v)", runner.deadline, runner.hasLimit)
	}
}
