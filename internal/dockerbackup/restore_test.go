package dockerbackup

// P12-3 restore tests. The fake Docker implements only the Engine calls a
// restore is allowed to make: there is no pull method at all, so "restore
// without a registry" is enforced by the interface, not by an assertion.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeRestoreDocker struct {
	images    map[string]dockerctl.ImageInfo
	volumes   map[string]protocol.DockerVolume
	loadTags  map[string]dockerctl.ImageInfo
	mountRoot string
	loads     []string
	created   []string
	removed   []string
	loadErr   error
}

func newFakeRestoreDocker(t *testing.T) *fakeRestoreDocker {
	return &fakeRestoreDocker{
		images: map[string]dockerctl.ImageInfo{}, volumes: map[string]protocol.DockerVolume{},
		loadTags: map[string]dockerctl.ImageInfo{}, mountRoot: filepath.Join(t.TempDir(), "volumes"),
	}
}

func (f *fakeRestoreDocker) LoadImage(_ context.Context,
	path string) (protocol.DockerImageLoadResult, error) {
	if f.loadErr != nil {
		return protocol.DockerImageLoadResult{}, f.loadErr
	}
	info, err := os.Stat(path)
	if err != nil {
		return protocol.DockerImageLoadResult{}, err
	}
	f.loads = append(f.loads, path)
	for ref, image := range f.loadTags {
		f.images[ref] = image
	}
	return protocol.DockerImageLoadResult{Bytes: info.Size()}, nil
}

func (f *fakeRestoreDocker) InspectImage(_ context.Context,
	ref string) (dockerctl.ImageInfo, error) {
	info, ok := f.images[ref]
	if !ok {
		return dockerctl.ImageInfo{}, dockerctl.Coded(protocol.CodeDockerImageNotFound, "missing")
	}
	return info, nil
}

func (f *fakeRestoreDocker) InspectVolume(_ context.Context,
	name string) (protocol.DockerVolume, error) {
	volume, ok := f.volumes[name]
	if !ok {
		return protocol.DockerVolume{}, dockerctl.Coded(protocol.CodeDockerContainerNotFound, "missing")
	}
	return volume, nil
}

func (f *fakeRestoreDocker) CreateVolume(_ context.Context,
	name string) (protocol.DockerVolume, error) {
	mountpoint := filepath.Join(f.mountRoot, name)
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return protocol.DockerVolume{}, err
	}
	volume := protocol.DockerVolume{Name: name, Driver: "local", Mountpoint: mountpoint}
	f.volumes[name] = volume
	f.created = append(f.created, name)
	return volume, nil
}

func (f *fakeRestoreDocker) RemoveVolume(_ context.Context, name, confirm string,
	force bool) (protocol.DockerVolumeRemoveResult, error) {
	if confirm != name {
		return protocol.DockerVolumeRemoveResult{}, dockerctl.Coded(
			protocol.CodeDockerConfirmInvalid, "confirm mismatch")
	}
	if _, ok := f.volumes[name]; !ok {
		return protocol.DockerVolumeRemoveResult{}, dockerctl.Coded(
			protocol.CodeDockerContainerNotFound, "missing")
	}
	delete(f.volumes, name)
	f.removed = append(f.removed, name)
	return protocol.DockerVolumeRemoveResult{Name: name, Removed: true}, nil
}

type restoreFixture struct {
	restorer *Restorer
	bundle   Bundle
	docker   *fakeRestoreDocker
	upCalls  []string
	upErr    error
}

func newRestoreFixture(t *testing.T) *restoreFixture {
	t.Helper()
	archive, source := exportedBundle(t)
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), archive, dest, DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	docker := newFakeRestoreDocker(t)
	image := source.images["busybox:1.36"]
	docker.loadTags = map[string]dockerctl.ImageInfo{
		"busybox:1.36": image, "busybox:latest": image,
	}
	fixture := &restoreFixture{docker: docker, bundle: bundle}
	fixture.restorer = &Restorer{
		Docker: docker, ProjectRoot: filepath.Join(t.TempDir(), "compose", "demo-root"),
		Arch: "amd64", Limits: DefaultLimits(),
		ComposeUp: func(_ context.Context, dir, project string) (string, error) {
			fixture.upCalls = append(fixture.upCalls, project+"@"+dir)
			return "up output", fixture.upErr
		},
		Persist: func(context.Context, string, string) error { return nil },
	}
	return fixture
}

func (f *restoreFixture) projectDir() string {
	return filepath.Join(f.restorer.ProjectRoot, "demo")
}

func TestRestorePlainBundle(t *testing.T) {
	fixture := newRestoreFixture(t)
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !result.Started || len(fixture.upCalls) != 1 ||
		fixture.upCalls[0] != "demo@"+fixture.projectDir() {
		t.Fatalf("started=%v up=%v", result.Started, fixture.upCalls)
	}
	assertRestoredProject(t, fixture)
	if len(fixture.docker.loads) != 1 {
		t.Fatalf("image loads = %v", fixture.docker.loads)
	}
	if len(fixture.docker.created) != 1 || fixture.docker.created[0] != "demo_dbdata" {
		t.Fatalf("created volumes = %v", fixture.docker.created)
	}
	mountpoint := fixture.docker.volumes["demo_dbdata"].Mountpoint
	body, err := os.ReadFile(filepath.Join(mountpoint, "db.txt"))
	if err != nil || string(body) != "hello volume\n" {
		t.Fatalf("volume data = %q err=%v", body, err)
	}
	if result.RolledBack || len(result.RollbackErrors) != 0 {
		t.Fatalf("rollback = %+v", result)
	}
}

func assertRestoredProject(t *testing.T, fixture *restoreFixture) {
	t.Helper()
	dir := fixture.projectDir()
	body, err := os.ReadFile(filepath.Join(dir, "binds", "data", "hello.txt"))
	if err != nil {
		body, err = os.ReadFile(filepath.Join(dir, "data", "hello.txt"))
	}
	if err != nil || string(body) != "hello bind\n" {
		t.Fatalf("bind data = %q err=%v", body, err)
	}
	for _, name := range []string{"compose.yaml", ".env"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %o", name, info.Mode().Perm())
		}
	}
}

func TestRestoreRejectsArchMismatch(t *testing.T) {
	fixture := newRestoreFixture(t)
	fixture.restorer.Arch = "arm64"
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	if len(result.Conflicts) == 0 || result.Conflicts[0].Kind != "arch" {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	if _, err := os.Stat(fixture.projectDir()); !os.IsNotExist(err) {
		t.Fatal("project directory was created despite the arch conflict")
	}
	if len(fixture.docker.loads) != 0 {
		t.Fatalf("images were loaded despite the arch conflict: %v", fixture.docker.loads)
	}
}

func TestRestoreRejectsImageTagConflict(t *testing.T) {
	fixture := newRestoreFixture(t)
	fixture.docker.images["busybox:1.36"] = dockerctl.ImageInfo{ID: "sha256:" + strings.Repeat("f", 64)}
	_, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	if len(fixture.docker.loads) != 0 {
		t.Fatalf("image load ran after a tag conflict: %v", fixture.docker.loads)
	}
}

func TestRestoreVolumeConflictAndSkip(t *testing.T) {
	fixture := newRestoreFixture(t)
	existingDir := filepath.Join(t.TempDir(), "existing-volume")
	if err := os.MkdirAll(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingDir, "keep.txt"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.docker.volumes["demo_dbdata"] = protocol.DockerVolume{
		Name: "demo_dbdata", Driver: "local", Mountpoint: existingDir,
	}
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("default policy error = %v", err)
	}
	if result.Conflicts[0].Kind != "volume" {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	skipped, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{VolumePolicy: protocol.DockerBackupVolumeSkip})
	if err != nil {
		t.Fatalf("skip restore: %v", err)
	}
	if len(fixture.docker.created) != 0 || fixture.docker.removed != nil {
		t.Fatalf("created=%v removed=%v", fixture.docker.created, fixture.docker.removed)
	}
	if body, _ := os.ReadFile(filepath.Join(existingDir, "keep.txt")); string(body) != "keep" {
		t.Fatal("existing volume data was overwritten")
	}
	if len(skipped.Volumes) != 1 || skipped.Volumes[0].Action != "skipped" {
		t.Fatalf("volumes = %+v", skipped.Volumes)
	}
}

func TestRestoreRejectsExistingProject(t *testing.T) {
	fixture := newRestoreFixture(t)
	dir := fixture.projectDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	if result.Conflicts[0].Kind != "project" {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	if body, _ := os.ReadFile(keep); string(body) != "keep" {
		t.Fatal("existing project data was touched")
	}
}

func TestRestoreRollsBackNewObjectsOnly(t *testing.T) {
	fixture := newRestoreFixture(t)
	fixture.upErr = errors.New("up failed")
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true})
	if err == nil {
		t.Fatal("expected the up failure")
	}
	if !result.RolledBack || len(result.RollbackErrors) != 0 {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(fixture.projectDir()); !os.IsNotExist(err) {
		t.Fatal("rollback kept the project directory")
	}
	if len(fixture.docker.removed) != 1 || fixture.docker.removed[0] != "demo_dbdata" {
		t.Fatalf("removed volumes = %v", fixture.docker.removed)
	}
	if len(fixture.docker.loads) != 1 {
		t.Fatalf("rollback must keep images, loads = %v", fixture.docker.loads)
	}
}

func TestRestoreSkipRollbackKeepsExistingVolume(t *testing.T) {
	fixture := newRestoreFixture(t)
	existingDir := filepath.Join(t.TempDir(), "existing-volume")
	if err := os.MkdirAll(existingDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.docker.volumes["demo_dbdata"] = protocol.DockerVolume{
		Name: "demo_dbdata", Driver: "local", Mountpoint: existingDir,
	}
	fixture.upErr = errors.New("up failed")
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true, VolumePolicy: protocol.DockerBackupVolumeSkip})
	if err == nil || !result.RolledBack {
		t.Fatalf("result = %+v err=%v", result, err)
	}
	if len(fixture.docker.removed) != 0 {
		t.Fatalf("rollback removed a pre-existing volume: %v", fixture.docker.removed)
	}
	if _, err := os.Stat(existingDir); err != nil {
		t.Fatal("rollback removed an existing volume directory")
	}
}

func TestRestoreRejectsImageIDMismatch(t *testing.T) {
	fixture := newRestoreFixture(t)
	wrong := dockerctl.ImageInfo{ID: "sha256:" + strings.Repeat("e", 64),
		OS: "linux", Architecture: "amd64"}
	fixture.docker.loadTags["busybox:1.36"] = wrong
	fixture.docker.loadTags["busybox:latest"] = wrong
	_, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if !isInvalid(err) {
		t.Fatalf("error = %v", err)
	}
	if _, statErr := os.Stat(fixture.projectDir()); !os.IsNotExist(statErr) {
		t.Fatal("the project directory survived an image ID mismatch")
	}
	if len(fixture.docker.created) != 0 {
		t.Fatalf("volumes were created after the image failure: %v", fixture.docker.created)
	}
}

func TestRestoreKeepsMatchingImage(t *testing.T) {
	fixture := newRestoreFixture(t)
	image := fixture.docker.loadTags["busybox:1.36"]
	fixture.docker.images["busybox:1.36"] = image
	fixture.docker.images["busybox:latest"] = image
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if len(fixture.docker.loads) != 0 {
		t.Fatalf("an identical image was loaded again: %v", fixture.docker.loads)
	}
	if len(result.Images) != 1 || result.Images[0].Action != "kept" {
		t.Fatalf("images = %+v", result.Images)
	}
}
