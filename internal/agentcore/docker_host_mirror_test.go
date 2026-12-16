package agentcore

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const mirrorInfoCommand = "docker info --format {{json .RegistryConfig.Mirrors}}"

func mirrorRunner(mirrors string) *fakeDockerHostRunner {
	runner := aptRunner()
	runner.outputs["systemctl restart docker"] = ""
	runner.outputs["systemctl is-active docker"] = "active"
	runner.outputs[mirrorInfoCommand] = mirrors
	runner.outputs["systemctl start docker"] = ""
	runner.outputs["systemctl enable docker"] = ""
	return runner
}

func newMirrorInstaller(t *testing.T, runner *fakeDockerHostRunner) (*dockerInstaller, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "daemon.json")
	d := newDockerInstaller("/run/x.sock")
	d.runner = runner
	d.daemonPath = path
	d.euid = func() int { return 0 }
	return d, path
}

func TestDockerMirrorApplyMergesBacksUpAndVerifies(t *testing.T) {
	runner := mirrorRunner(`["https://mirror.example"]`)
	d, path := newMirrorInstaller(t, runner)
	original := []byte(`{"log-driver":"json-file"}`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors:    []string{"https://mirror.example"},
		InsecureRegistries: []string{"reg:5000"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Restarted || !out.Verified || out.RestartSkipped {
		t.Fatalf("result = %+v", out)
	}
	if out.Backup != path+dockerDaemonBackupSuf {
		t.Fatalf("backup = %q", out.Backup)
	}
	backup, err := os.ReadFile(out.Backup)
	if err != nil || string(backup) != string(original) {
		t.Fatalf("backup = %q, %v", backup, err)
	}
	var doc map[string]any
	written, _ := os.ReadFile(path)
	if err := json.Unmarshal(written, &doc); err != nil {
		t.Fatalf("written file: %v\n%s", err, written)
	}
	if doc["log-driver"] != "json-file" {
		t.Fatalf("unknown key lost: %s", written)
	}
	if got := doc["registry-mirrors"].([]any); len(got) != 1 || got[0] != "https://mirror.example" {
		t.Fatalf("mirrors = %v", doc["registry-mirrors"])
	}
	if out.VerifiedMirrors[0] != "https://mirror.example" {
		t.Fatalf("verified = %v", out.VerifiedMirrors)
	}
	var restarts int
	for _, call := range runner.calls {
		if strings.Join(call, " ") == "systemctl restart docker" {
			restarts++
		}
	}
	if restarts != 1 {
		t.Fatalf("restarts = %d, calls = %v", restarts, runner.calls)
	}
}

func TestDockerMirrorApplyWithoutDockerSkipsRestart(t *testing.T) {
	runner := &fakeDockerHostRunner{
		paths:   map[string]string{"apt-get": "/usr/bin/apt-get"},
		outputs: map[string]string{},
	}
	d, path := newMirrorInstaller(t, runner)
	out, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !out.RestartSkipped || out.Restarted || !out.Verified {
		t.Fatalf("result = %+v", out)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("daemon.json not written: %v", err)
	}
}

func TestDockerMirrorApplyRollsBackOnRestartFailure(t *testing.T) {
	runner := mirrorRunner(`["https://mirror.example"]`)
	runner.fails = map[string]bool{"systemctl restart docker": true}
	d, path := newMirrorInstaller(t, runner)
	original := []byte(`{"registry-mirrors":["https://old.example"]}`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err == nil || !strings.Contains(err.Error(), "重启 Docker 失败") {
		t.Fatalf("error = %v", err)
	}
	if dockerctl.CodeOf(err) != protocol.CodeDockerError {
		t.Fatalf("code = %q", dockerctl.CodeOf(err))
	}
	restored, readErr := os.ReadFile(path)
	if readErr != nil || string(restored) != string(original) {
		t.Fatalf("file not rolled back: %q, %v", restored, readErr)
	}
}

func TestDockerMirrorApplyRollsBackOnVerifyMismatch(t *testing.T) {
	runner := mirrorRunner(`["https://other.example"]`)
	d, path := newMirrorInstaller(t, runner)
	original := []byte(`{"log-driver":"journald"}`)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err == nil || !strings.Contains(err.Error(), "镜像源验证失败") {
		t.Fatalf("error = %v", err)
	}
	restored, readErr := os.ReadFile(path)
	if readErr != nil || string(restored) != string(original) {
		t.Fatalf("file not rolled back: %q, %v", restored, readErr)
	}
	// Rollback restarts once after the failed verify, so the daemon is left on
	// the restored file rather than on nothing.
	var restarts int
	for _, call := range runner.calls {
		if strings.Join(call, " ") == "systemctl restart docker" {
			restarts++
		}
	}
	if restarts != 2 {
		t.Fatalf("restarts = %d, calls = %v", restarts, runner.calls)
	}
}

func TestDockerMirrorRequiresRoot(t *testing.T) {
	d, path := newMirrorInstaller(t, mirrorRunner(`[]`))
	d.euid = func() int { return 1000 }
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	})
	if err == nil || dockerctl.CodeOf(err) != protocol.CodeDockerRootRequired {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("non-root wrote the file: %v", statErr)
	}
}

func TestDockerMirrorRejectsInvalidMirrorBeforeWriting(t *testing.T) {
	d, path := newMirrorInstaller(t, mirrorRunner(`[]`))
	_, err := d.ApplyMirror(context.Background(), protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"ftp://mirror"},
	})
	if err == nil || dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("invalid mirror wrote the file: %v", statErr)
	}
}

func TestDockerStatusReportsMirrors(t *testing.T) {
	d, path := newMirrorInstaller(t, aptRunner())
	if err := os.WriteFile(path, []byte(`{"registry-mirrors":["https://m.example"],`+
		`"insecure-registries":["reg:5000"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := d.Status(context.Background())
	if len(out.Mirrors) != 1 || out.Mirrors[0] != "https://m.example" ||
		out.InsecureRegistries[0] != "reg:5000" {
		t.Fatalf("mirrors = %+v", out)
	}
	if out.DaemonConfig != path {
		t.Fatalf("daemon config = %q", out.DaemonConfig)
	}
}

// The engine card is only attached while the socket answers; readEngineStatus
// owns that merge and is tested with the daemon flag set directly.
func TestDockerStatusAttachesEngineInfo(t *testing.T) {
	d, _ := newMirrorInstaller(t, aptRunner())
	d.info = &fakeEngineInfo{info: protocol.DockerEngineInfo{Version: "29.1.0", StorageDriver: "overlay2"}}
	out := protocol.DockerHostStatus{DaemonRunning: true}
	d.readEngineStatus(context.Background(), &out)
	if out.Engine == nil || out.Engine.StorageDriver != "overlay2" || out.EngineError != "" {
		t.Fatalf("engine = %+v error = %q", out.Engine, out.EngineError)
	}
	if out.StorageDriver != "overlay2" || out.RootDir != "" || out.APIVersion != "" {
		t.Fatalf("flat copies = %+v", out)
	}
}

type fakeEngineInfo struct{ info protocol.DockerEngineInfo }

func (f *fakeEngineInfo) EngineInfo(context.Context) (protocol.DockerEngineInfo, error) {
	return f.info, nil
}

func TestDockerStatusReportsInvalidDaemonConfig(t *testing.T) {
	d, path := newMirrorInstaller(t, aptRunner())
	if err := os.WriteFile(path, []byte(`{"registry-mirrors":`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := d.Status(context.Background())
	if out.DaemonConfigError == "" {
		t.Fatalf("invalid config not reported: %+v", out)
	}
}

// The install plan must apply daemon.json before the service starts, otherwise
// a host with a configured mirror still starts Hub-only Docker.
func TestDockerInstallPlanConfiguresBeforeService(t *testing.T) {
	d, _ := newMirrorInstaller(t, mirrorRunner(`[]`))
	steps, err := d.plan()
	if err != nil {
		t.Fatal(err)
	}
	configIndex, serviceIndex := -1, -1
	for i, step := range steps {
		switch {
		case strings.Contains(step.Title, "镜像源配置"):
			configIndex = i
		case step.Title == "启用并启动 docker 服务":
			serviceIndex = i
		}
	}
	if configIndex < 0 || serviceIndex < 0 || configIndex > serviceIndex {
		t.Fatalf("config=%d service=%d steps=%+v", configIndex, serviceIndex, steps)
	}
}

func TestDockerInstallConfigStepRefusesBrokenFile(t *testing.T) {
	d, path := newMirrorInstaller(t, mirrorRunner(`[]`))
	if err := os.WriteFile(path, []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ensureDaemonConfig(); err == nil {
		t.Fatal("an array daemon.json must fail the plan")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ensureDaemonConfig(); err != nil {
		t.Fatalf("missing file must be a no-op: %v", err)
	}
}

// An install can carry the mirror config: the plan writes it after the packages
// and before the service start, so the daemon's first run uses it.
func TestDockerInstallWithMirrorWritesConfig(t *testing.T) {
	runner := mirrorRunner(`["https://mirror.example"]`)
	d, path := newMirrorInstaller(t, runner)
	cfg := &protocol.DockerMirrorConfig{
		RegistryMirrors: []string{"https://mirror.example"},
	}
	if _, err := d.StartWithMirror(context.Background(), dockerConfirmToken, cfg); err != nil {
		t.Fatal(err)
	}
	status := waitInstall(t, d)
	if status.Install == nil || status.Install.Failed {
		t.Fatalf("install = %+v", status.Install)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("daemon.json not written by the plan: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc["registry-mirrors"].([]any); len(got) != 1 || got[0] != "https://mirror.example" {
		t.Fatalf("mirrors = %v", doc["registry-mirrors"])
	}
}

func TestDockerInstallWithBadMirrorRefusedBeforePlan(t *testing.T) {
	d, path := newMirrorInstaller(t, mirrorRunner(`[]`))
	_, err := d.StartWithMirror(context.Background(), dockerConfirmToken,
		&protocol.DockerMirrorConfig{RegistryMirrors: []string{"ftp://mirror"}})
	if err == nil || dockerctl.CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("invalid install mirror wrote the file")
	}
}
