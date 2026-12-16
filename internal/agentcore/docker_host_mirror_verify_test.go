package agentcore

// The restart → wait → verify half of a mirror write, and the file mode the
// write leaves behind. Split from docker_host_mirror_test.go for the file
// budget.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"saopanel/pkg/protocol"
)

// openrcMirrorRunner is an Alpine-shaped host: no systemd, the init script
// returns as soon as dockerd is forked.
func openrcMirrorRunner() *fakeDockerHostRunner {
	return &fakeDockerHostRunner{
		paths: map[string]string{"docker": "/usr/bin/docker", "rc-service": "/sbin/rc-service"},
		outputs: map[string]string{
			"docker --version":          "Docker version 29.10.1, build abc",
			"rc-service docker restart": "",
			"rc-service docker status":  "started",
			mirrorInfoCommand:           `["https://mirror.example"]`,
		},
		fails: map[string]bool{},
	}
}

// flakyInfoRunner fails the first n `docker info` calls, the way a daemon that
// has not created its socket yet does.
type flakyInfoRunner struct {
	inner *fakeDockerHostRunner
	fails int
	seen  int
}

func (r *flakyInfoRunner) LookPath(name string) (string, error) { return r.inner.LookPath(name) }

func (r *flakyInfoRunner) Run(ctx context.Context, env []string, name string,
	args ...string) ([]byte, []byte, error) {
	out, errOut, err := r.inner.Run(ctx, env, name, args...)
	if filepath.Base(name) == "docker" && len(args) > 0 && args[0] == "info" {
		r.seen++
		if r.seen <= r.fails {
			return nil, []byte("Cannot connect to the Docker daemon at unix:///var/run/docker.sock."),
				errors.New("exit status 1")
		}
	}
	return out, errOut, err
}

func countCalls(runner *fakeDockerHostRunner, line string) int {
	n := 0
	for _, call := range runner.calls {
		if strings.Join(call, " ") == line {
			n++
		}
	}
	return n
}

// A daemon that is not answering yet is retried, not treated as a verdict on
// the mirror: the file stays and the save succeeds once `docker info` works.
func TestDockerMirrorWaitsForDaemonBeforeVerify(t *testing.T) {
	runner := openrcMirrorRunner()
	d, path := newMirrorInstaller(t, runner)
	d.verifyWait = 5 * time.Second
	flaky := &flakyInfoRunner{inner: runner, fails: 2}
	d.runner = flaky
	out, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err != nil {
		t.Fatalf("save rolled back on a daemon that was still starting: %v", err)
	}
	if !out.Restarted || !out.Verified || flaky.seen != 3 {
		t.Fatalf("result = %+v, docker info calls = %d", out, flaky.seen)
	}
	if got := countCalls(runner, "rc-service docker restart"); got != 1 {
		t.Fatalf("restarts = %d, want 1 (no rollback)", got)
	}
	written, _ := os.ReadFile(path)
	if !strings.Contains(string(written), "mirror.example") {
		t.Fatalf("file = %s", written)
	}
}

// A daemon that never answers keeps the written file: the cause is the service,
// and a second restart would only interrupt the containers again.
func TestDockerMirrorKeepsConfigWhenDaemonNeverAnswers(t *testing.T) {
	runner := openrcMirrorRunner()
	d, path := newMirrorInstaller(t, runner)
	d.verifyWait = 100 * time.Millisecond
	flaky := &flakyInfoRunner{inner: runner, fails: 1000}
	d.runner = flaky
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err == nil || !strings.Contains(err.Error(), "守护进程没有应答") {
		t.Fatalf("err = %v", err)
	}
	if got := countCalls(runner, "rc-service docker restart"); got != 1 {
		t.Fatalf("restarts = %d, want 1 (no rollback)", got)
	}
	written, _ := os.ReadFile(path)
	if !strings.Contains(string(written), "mirror.example") {
		t.Fatalf("file was rolled back: %s", written)
	}
}

// A unit that does not come back is a service state, not a mirror problem.
func TestDockerMirrorKeepsConfigWhenUnitStaysInactive(t *testing.T) {
	runner := mirrorRunner(`["https://mirror.example"]`)
	runner.fails = map[string]bool{"systemctl is-active docker": true}
	d, path := newMirrorInstaller(t, runner)
	d.serviceWait = 20 * time.Millisecond
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err == nil || !strings.Contains(err.Error(), "服务未就绪") {
		t.Fatalf("err = %v", err)
	}
	if got := countCalls(runner, "systemctl restart docker"); got != 1 {
		t.Fatalf("restarts = %d, want 1 (no rollback)", got)
	}
	if got := countCalls(runner, mirrorInfoCommand); got != 0 {
		t.Fatalf("docker info ran %d times against an inactive unit", got)
	}
	written, _ := os.ReadFile(path)
	if !strings.Contains(string(written), "mirror.example") {
		t.Fatalf("file was rolled back: %s", written)
	}
}

// A restricted daemon.json keeps its mode, and so does its backup.
func TestDockerMirrorKeepsDaemonFileMode(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	runner := mirrorRunner(`["https://mirror.example"]`)
	d, path := newMirrorInstaller(t, runner)
	if err := os.WriteFile(path, []byte(`{"log-driver":"json-file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, path + dockerDaemonBackupSuf} {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v, want 0600", filepath.Base(file), info.Mode().Perm())
		}
	}
}

// The mode survives a umask that would otherwise narrow the new inode.
func TestDockerMirrorKeepsWideModeUnderStrictUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	runner := mirrorRunner(`["https://mirror.example"]`)
	d, path := newMirrorInstaller(t, runner)
	if err := os.WriteFile(path, []byte(`{"log-driver":"json-file"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { // the umask above narrowed it
		t.Fatal(err)
	}
	if _, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{path, path + dockerDaemonBackupSuf} {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Fatalf("%s mode = %v, want 0644", filepath.Base(file), info.Mode().Perm())
		}
	}
}
