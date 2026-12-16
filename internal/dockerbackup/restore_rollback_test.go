package dockerbackup

// Rollback of a failed restore. The clean-up runs on a context detached from
// the request, undoes a compose up that failed half-way and the project
// registration Persist wrote, and reports what it could not remove instead of
// claiming a clean rollback.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// ctxAwareDocker honours the context the way the Engine client does: a
// cancelled request fails the call.
type ctxAwareDocker struct {
	*fakeRestoreDocker
}

func (f ctxAwareDocker) RemoveVolume(ctx context.Context, name, confirm string,
	force bool) (protocol.DockerVolumeRemoveResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.DockerVolumeRemoveResult{}, err
	}
	return f.fakeRestoreDocker.RemoveVolume(ctx, name, confirm, force)
}

type rollbackFixture struct {
	bundle    Bundle
	docker    ctxAwareDocker
	restorer  *Restorer
	events    []string
	forgot    []string
	upErr     error
	downErr   error
	forgetErr error
}

func newRollbackFixture(t *testing.T) *rollbackFixture {
	t.Helper()
	archive, source := exportedBundle(t)
	bundle, err := ReadBundle(context.Background(), archive,
		filepath.Join(t.TempDir(), "extract"), DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	fake := newFakeRestoreDocker(t)
	for ref, image := range source.images {
		fake.loadTags[ref] = image
	}
	fixture := &rollbackFixture{bundle: bundle, docker: ctxAwareDocker{fake}}
	fixture.restorer = &Restorer{
		Docker: fixture.docker, ProjectRoot: filepath.Join(t.TempDir(), "compose"),
		Arch: "amd64", Limits: DefaultLimits(),
		Persist: func(context.Context, string, string) error {
			fixture.events = append(fixture.events, "persist")
			return nil
		},
		ComposeUp: func(context.Context, string, string) (string, error) {
			fixture.events = append(fixture.events, "up")
			return "up output", fixture.upErr
		},
		ComposeDown: func(context.Context, string, string) error {
			fixture.events = append(fixture.events, "down")
			return fixture.downErr
		},
		Forget: func(_ context.Context, project string) error {
			fixture.forgot = append(fixture.forgot, project)
			return fixture.forgetErr
		},
	}
	return fixture
}

func (f *rollbackFixture) projectDir() string {
	return filepath.Join(f.restorer.ProjectRoot, "demo")
}

func TestRestoreRollbackSurvivesCancelledContext(t *testing.T) {
	fixture := newRollbackFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	fixture.restorer.ComposeUp = func(context.Context, string, string) (string, error) {
		cancel() // the browser tab closed while compose up was running
		return "", errors.New("context canceled")
	}
	result, err := fixture.restorer.Restore(ctx, fixture.bundle, RestoreOptions{Start: true})
	if err == nil {
		t.Fatal("expected the up failure")
	}
	if !result.RolledBack || len(result.RollbackErrors) != 0 {
		t.Fatalf("rollback = %+v", result)
	}
	if len(fixture.docker.removed) != 1 || fixture.docker.removed[0] != "demo_dbdata" {
		t.Fatalf("removed volumes = %v", fixture.docker.removed)
	}
	if _, statErr := os.Stat(fixture.projectDir()); !os.IsNotExist(statErr) {
		t.Fatal("rollback kept the project directory")
	}
	if len(fixture.forgot) != 1 {
		t.Fatalf("forgot = %v", fixture.forgot)
	}
}

func TestRestoreFailedStartRunsComposeDownBeforeRemoving(t *testing.T) {
	fixture := newRollbackFixture(t)
	fixture.upErr = errors.New("port is already allocated")
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true})
	if err == nil || !result.RolledBack || len(result.RollbackErrors) != 0 {
		t.Fatalf("restore = %+v err=%v", result, err)
	}
	if got := strings.Join(fixture.events, ","); got != "persist,up,down" {
		t.Fatalf("events = %s", got)
	}
}

func TestRestoreWithoutStartNeverRunsComposeDown(t *testing.T) {
	fixture := newRollbackFixture(t)
	if _, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := strings.Join(fixture.events, ","); got != "persist" {
		t.Fatalf("events = %s", got)
	}
	if len(fixture.forgot) != 0 {
		t.Fatalf("a successful restore forgot the project: %v", fixture.forgot)
	}
}

func TestRestoreRollbackStopsWhenComposeDownFails(t *testing.T) {
	fixture := newRollbackFixture(t)
	fixture.upErr = errors.New("up failed")
	fixture.downErr = errors.New("daemon unreachable")
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true})
	if err == nil {
		t.Fatal("expected the up failure")
	}
	if result.RolledBack {
		t.Fatalf("a failed compose down was reported as a clean rollback: %+v", result)
	}
	if len(result.RollbackErrors) != 1 ||
		!strings.Contains(result.RollbackErrors[0], "compose down 失败") {
		t.Fatalf("rollback errors = %v", result.RollbackErrors)
	}
	if len(fixture.docker.removed) != 0 || len(fixture.forgot) != 0 {
		t.Fatalf("clean-up went on: removed=%v forgot=%v", fixture.docker.removed, fixture.forgot)
	}
	if _, statErr := os.Stat(fixture.projectDir()); statErr != nil {
		t.Fatalf("project directory was removed after a failed compose down: %v", statErr)
	}
}

func TestRestoreRollbackReportsFailedForget(t *testing.T) {
	fixture := newRollbackFixture(t)
	fixture.upErr = errors.New("up failed")
	fixture.forgetErr = errors.New("database is locked")
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{Start: true})
	if err == nil {
		t.Fatal("expected the up failure")
	}
	if result.RolledBack || len(result.RollbackErrors) != 1 ||
		!strings.Contains(result.RollbackErrors[0], "撤销项目登记失败") {
		t.Fatalf("result = %+v", result)
	}
	if len(fixture.docker.removed) != 1 {
		t.Fatalf("removed volumes = %v", fixture.docker.removed)
	}
}
