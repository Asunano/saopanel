package dockerbackup

// A container bundle has no restore path of its own: the generated compose
// project is read by the P12-3 reader and restored by the P12-3 restorer. This
// test proves the round trip and that restore never pulls an image (the
// RestoreDocker interface has no pull method at all).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
)

func TestContainerBundleRestoresThroughExistingImport(t *testing.T) {
	fixture := newContainerFixture(t)
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: false})
	if err != nil {
		t.Fatalf("ExportContainer: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), result.Archive, dest,
		DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if bundle.Manifest.Kind != "container" || bundle.Manifest.ContainerName != "webapp" {
		t.Fatalf("manifest = %+v", bundle.Manifest)
	}
	docker := newFakeRestoreDocker(t)
	image := fixture.docker.images["busybox:1.36"]
	docker.loadTags = map[string]dockerctl.ImageInfo{"busybox:1.36": image}
	var upCalls []string
	restorer := &Restorer{
		Docker: docker, ProjectRoot: filepath.Join(t.TempDir(), "compose-root"),
		Arch: "amd64", Limits: DefaultLimits(),
		ComposeUp: func(_ context.Context, dir, project string) (string, error) {
			upCalls = append(upCalls, project+"@"+dir)
			return "up output", nil
		},
	}
	restored, err := restorer.Restore(context.Background(), bundle, RestoreOptions{Start: true})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if restored.Project != "webapp" || !restored.Started ||
		len(upCalls) != 1 || upCalls[0] != "webapp@"+restored.ProjectDir {
		t.Fatalf("restore result = %+v up=%v", restored, upCalls)
	}
	assertRestoredContainerProject(t, restorer, docker, restored.ProjectDir)
}

func assertRestoredContainerProject(t *testing.T, restorer *Restorer,
	docker *fakeRestoreDocker, dir string) {
	t.Helper()
	compose, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		t.Fatalf("compose.yaml: %v", err)
	}
	for _, needle := range []string{
		"container_name: webapp", "image: busybox:1.36", "SECRET_TOKEN=raw-secret",
		"./binds/0:/app:ro", "./binds/1:/etc/app.conf", "name: webdata",
	} {
		if !strings.Contains(string(compose), needle) {
			t.Fatalf("restored compose misses %q:\n%s", needle, compose)
		}
	}
	if body, err := os.ReadFile(filepath.Join(dir, "binds", "0", "hello.txt")); err != nil ||
		string(body) != "hello bind\n" {
		t.Fatalf("restored bind dir = %q err=%v", body, err)
	}
	if body, err := os.ReadFile(filepath.Join(dir, "binds", "1")); err != nil ||
		string(body) != "mode=prod\n" {
		t.Fatalf("restored file bind = %q err=%v", body, err)
	}
	assertRestoredContainerVolumes(t, docker)
	if len(docker.loads) != 1 {
		t.Fatalf("image loads = %v", docker.loads)
	}
}

func assertRestoredContainerVolumes(t *testing.T, docker *fakeRestoreDocker) {
	t.Helper()
	if len(docker.created) != 2 {
		t.Fatalf("created volumes = %v", docker.created)
	}
	for name, want := range map[string]string{
		"webdata": "db.txt", "anonvol123": "cache.txt",
	} {
		volume, ok := docker.volumes[name]
		if !ok {
			t.Fatalf("volume %s was not created", name)
		}
		if _, err := os.Stat(filepath.Join(volume.Mountpoint, want)); err != nil {
			t.Fatalf("volume %s data missing: %v", name, err)
		}
	}
}
