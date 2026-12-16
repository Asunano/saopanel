package dockerbackup

// Standalone-container export consistency and options: quiescent containers
// need no lifecycle call, online export says so, a failed stop publishes
// nothing, a failed restart keeps the published archive, image dedupe is
// reused, and a password seals the finished bundle.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestExportContainerNotRunningNeedsNoRestart(t *testing.T) {
	fixture := newContainerFixture(t)
	fixture.docker.running = false
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: true})
	if err != nil {
		t.Fatalf("ExportContainer: %v", err)
	}
	if !result.Manifest.Consistent || !contains(result.Manifest.Warnings, "未运行") {
		t.Fatalf("manifest = %+v", result.Manifest)
	}
	for _, event := range fixture.docker.events {
		if strings.HasPrefix(event, protocol.DockerActionStop+":") ||
			strings.HasPrefix(event, protocol.DockerActionStart+":") {
			t.Fatalf("quiescent container was stopped/started: %v", fixture.docker.events)
		}
	}
}

func TestExportContainerOnlineLeavesConsistentFalse(t *testing.T) {
	fixture := newContainerFixture(t)
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: false})
	if err != nil {
		t.Fatalf("ExportContainer: %v", err)
	}
	if result.Manifest.Consistent || !contains(result.Manifest.Warnings, "在线导出") {
		t.Fatalf("manifest = %+v", result.Manifest)
	}
}

func TestExportContainerStopFailureAbortsBeforeArchive(t *testing.T) {
	fixture := newContainerFixture(t)
	fixture.docker.stopErr = errors.New("stop denied")
	if _, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: true}); err == nil {
		t.Fatal("stop failure accepted")
	}
	assertNoContainerArchive(t, fixture)
	if !hasEventPrefix(fixture.docker.events, protocol.DockerActionStart+":") {
		t.Fatalf("best-effort restart missing: %v", fixture.docker.events)
	}
}

func hasEventPrefix(events []string, prefix string) bool {
	for _, event := range events {
		if strings.HasPrefix(event, prefix) {
			return true
		}
	}
	return false
}

func assertNoContainerArchive(t *testing.T, fixture *containerFixture) {
	t.Helper()
	root := fixture.exporter.BackupRoot
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasSuffix(entry.Name(), ".tar.gz") || strings.HasSuffix(entry.Name(), ".enc") {
			t.Fatalf("archive published after a failed stop: %s", path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestExportContainerRestartFailureKeepsPublishedArchive(t *testing.T) {
	fixture := newContainerFixture(t)
	fixture.docker.startErr = errors.New("start denied")
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: true})
	if err == nil || !strings.Contains(err.Error(), "备份已生成") {
		t.Fatalf("err = %v", err)
	}
	if result.Name == "" || result.Archive == "" {
		t.Fatalf("published archive was lost: %+v", result)
	}
	if _, statErr := os.Stat(result.Archive); statErr != nil {
		t.Fatalf("archive missing: %v", statErr)
	}
}

func TestContainerExportDeduplicatesImageByID(t *testing.T) {
	fixture := newContainerFixture(t)
	staging := t.TempDir()
	images, err := fixture.exporter.writer().exportImages(context.Background(), staging,
		[]string{"busybox:1.36", "busybox:latest"})
	if err != nil {
		t.Fatalf("exportImages: %v", err)
	}
	if len(images) != 1 || len(images[0].Entry.Refs) != 2 {
		t.Fatalf("images = %+v", images)
	}
	tars, err := filepath.Glob(filepath.Join(staging, "images", "*.tar"))
	if err != nil || len(tars) != 1 {
		t.Fatalf("image tars = %v err=%v", tars, err)
	}
}

func TestExportContainerEncryptedRoundTrip(t *testing.T) {
	const password = "container password"
	fixture := newContainerFixture(t)
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: false, Password: password})
	if err != nil {
		t.Fatalf("ExportContainer: %v", err)
	}
	if !result.Encrypted || !strings.HasSuffix(result.Name, ".tar.gz.enc") {
		t.Fatalf("result = %+v", result)
	}
	bundle, err := ReadBundle(context.Background(), result.Archive,
		filepath.Join(t.TempDir(), "extract"), DefaultLimits(), password)
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if bundle.Manifest.Kind != "container" ||
		bundle.Manifest.ContainerName != "webapp" || !bundle.Encrypted {
		t.Fatalf("bundle manifest = %+v", bundle.Manifest)
	}
}
