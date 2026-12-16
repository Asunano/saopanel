package dockerbackup

// P12 export encryption and consistency: a password wraps the finished tar.gz
// and the reader accepts it; stop/start runs only when the project was running,
// a failed stop aborts before any archive, and a restart failure is reported
// without hiding the archive that was already published.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeCompose struct {
	events   []string
	running  bool
	stopErr  error
	startErr error
	onStart  func() error
}

func (f *fakeCompose) StopProject(_ context.Context, project string) (bool, error) {
	f.events = append(f.events, "stop:"+project)
	return f.running, f.stopErr
}

func (f *fakeCompose) StartProject(_ context.Context, project string) error {
	f.events = append(f.events, "start:"+project)
	if f.onStart != nil {
		if err := f.onStart(); err != nil {
			return err
		}
	}
	return f.startErr
}

func (f *fakeCompose) calls(prefix string) int {
	n := 0
	for _, event := range f.events {
		if strings.HasPrefix(event, prefix) {
			n++
		}
	}
	return n
}

func TestExportPlainStillWritesTarGz(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if result.Encrypted || result.Name != "20261212-101755.tar.gz" {
		t.Fatalf("plain result = %+v", result)
	}
	if strings.HasSuffix(result.Name, ".enc") {
		t.Fatalf("plain name = %q", result.Name)
	}
	if result.Manifest.Consistent {
		t.Fatal("online export claimed consistency")
	}
}

func TestExportEncryptedRoundTrip(t *testing.T) {
	const password = "s3cret export password"
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Password: password})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	assertEncryptedResult(t, result, password)
	assertEncryptedReadable(t, result, password)
}

func assertEncryptedResult(t *testing.T, result Result, password string) {
	t.Helper()
	if !result.Encrypted || result.Name != "20261212-101755.tar.gz.enc" {
		t.Fatalf("encrypted result = %+v", result)
	}
	info, err := os.Stat(result.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if result.Bytes != info.Size() {
		t.Fatalf("bytes = %d, file = %d", result.Bytes, info.Size())
	}
	raw, err := os.ReadFile(result.Archive)
	if err != nil {
		t.Fatal(err)
	}
	if result.SHA256 != sha(raw) {
		t.Fatal("sha256 does not cover the published encrypted bytes")
	}
	if strings.Contains(string(raw), password) || strings.Contains(string(raw), "manifest.json") {
		t.Fatal("encrypted archive exposes plaintext content")
	}
	for _, doc := range []any{result.Manifest, result} {
		encoded, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(encoded), password) {
			t.Fatal("password appears in the manifest or result")
		}
	}
	if !contains(result.Manifest.Warnings, "密码加密") {
		t.Fatalf("encryption warning missing: %v", result.Manifest.Warnings)
	}
}

func assertEncryptedReadable(t *testing.T, result Result, password string) {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), result.Archive, dest,
		DefaultLimits(), password)
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if !bundle.Encrypted || bundle.Manifest.Project != "demo" {
		t.Fatalf("bundle = %+v", bundle)
	}
	if body, err := os.ReadFile(filepath.Join(dest, "binds", "data", "hello.txt")); err != nil ||
		string(body) != "hello bind\n" {
		t.Fatalf("bind data = %q err=%v", body, err)
	}
	if bundle.Manifest.ComposeSHA256 != result.Manifest.ComposeSHA256 {
		t.Fatal("manifest changed through the encrypted round trip")
	}
	decodedManifest, err := json.Marshal(bundle.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(decodedManifest), password) {
		t.Fatal("password appears in the manifest stored inside the archive")
	}
	for _, wrong := range []string{"", "wrong password"} {
		if _, err := ReadBundle(context.Background(), result.Archive,
			filepath.Join(t.TempDir(), "wrong"), DefaultLimits(), wrong); dockerctl.CodeOf(err) !=
			protocol.CodeDockerBackupEncrypted {
			t.Fatalf("password %q error = %v", wrong, err)
		}
	}
}

func TestExportStopBeforeReadAndRestartAfterPublish(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	compose := &fakeCompose{running: true}
	archive := filepath.Join(root, "docker", "backups", "projects", "demo",
		"20261212-101755.tar.gz")
	restartSawArchive := false
	compose.onStart = func() error {
		if _, err := os.Stat(archive); err != nil {
			return err
		}
		restartSawArchive = true
		return nil
	}
	exporter := newTestExporter(root, docker)
	exporter.Compose = compose
	result, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Stop: true})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if !result.Manifest.Consistent || !contains(result.Manifest.Warnings, "已停止") {
		t.Fatalf("manifest = %+v", result.Manifest)
	}
	if compose.calls("stop:") != 1 || compose.calls("start:") != 1 {
		t.Fatalf("events = %v", compose.events)
	}
	if !restartSawArchive {
		t.Fatal("project restarted before the archive was published")
	}
	if _, err := os.Stat(result.Archive); err != nil {
		t.Fatalf("archive: %v", err)
	}
}

func TestExportStopQuiescentProjectNeedsNoStart(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	compose := &fakeCompose{running: false}
	exporter := newTestExporter(root, docker)
	exporter.Compose = compose
	result, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Stop: true})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if !result.Manifest.Consistent || !contains(result.Manifest.Warnings, "没有运行中的容器") {
		t.Fatalf("manifest = %+v", result.Manifest)
	}
	if compose.calls("start:") != 0 {
		t.Fatalf("start ran for a stopped project: %v", compose.events)
	}
}

func TestExportStopFailureAbortsBeforeArchiveAndRestarts(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	compose := &fakeCompose{running: true, stopErr: errors.New("stop failed")}
	exporter := newTestExporter(root, docker)
	exporter.Compose = compose
	_, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Stop: true})
	if err == nil || !strings.Contains(err.Error(), "停止 Compose 项目失败") {
		t.Fatalf("err = %v", err)
	}
	if compose.calls("start:") != 1 {
		t.Fatalf("a partially stopped project was not restarted: %v", compose.events)
	}
	archives, _ := filepath.Glob(filepath.Join(root, "docker", "backups", "projects", "demo", "*.tar.gz*"))
	if len(archives) != 0 {
		t.Fatalf("archive published after failed stop: %v", archives)
	}
}

func TestExportStopWithoutComposeControlFails(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	_, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Stop: true})
	if err == nil || !strings.Contains(err.Error(), "Compose 管理后端") {
		t.Fatalf("err = %v", err)
	}
}

func TestExportRestartFailureReportsPublishedArchive(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	compose := &fakeCompose{running: true, startErr: errors.New("start failed")}
	exporter := newTestExporter(root, docker)
	exporter.Compose = compose
	result, err := exporter.Export(context.Background(), "demo", projectDir,
		ExportOptions{Stop: true})
	if err == nil || !strings.Contains(err.Error(), "重新启动失败") ||
		!strings.Contains(err.Error(), "20261212-101755.tar.gz") {
		t.Fatalf("err = %v", err)
	}
	if result.Name != "20261212-101755.tar.gz" {
		t.Fatalf("published result was lost: %+v", result)
	}
	if _, statErr := os.Stat(result.Archive); statErr != nil {
		t.Fatalf("restart failure removed the archive: %v", statErr)
	}
}
