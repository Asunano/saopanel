package dockerbackup

// Restore options: port overrides and ownership overrides. The fixture is a
// real bundle from the real exporter whose bind and volume data belong to a
// non-root user, so "the manifest's ownership" is something a restore actually
// has to reproduce.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

const optionsCompose = `# 部署说明：注释与顺序都属于用户
services:
  web:
    image: busybox:1.36
    ports:
      - "8090:80"
      - "127.0.0.1:8443:443"
    volumes:
      - ./data:/data
  worker:
    image: busybox:latest
    volumes:
      - dbdata:/var/lib/db
volumes:
  dbdata: {}
`

const (
	bindOwnerUID = 1000
	bindOwnerGID = 1000
	volOwnerUID  = 1500
	volOwnerGID  = 1500
)

type optionsFixture struct {
	*restoreFixture
	root      string
	sourceDir string
}

// newOptionsFixture exports a project whose compose publishes two host ports
// and whose bind/volume data is owned by a non-root user.
func newOptionsFixture(t *testing.T) *optionsFixture {
	return newOptionsFixtureWith(t, nil)
}

// newOptionsFixtureWith adds compose side files (an override file, for example)
// before the export, so the bundle carries them.
func newOptionsFixtureWith(t *testing.T, extra map[string]string) *optionsFixture {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("属主恢复需要 root：agent 以 root 运行")
	}
	root, sourceDir, source := newExportFixture(t)
	mustWrite(t, filepath.Join(sourceDir, "compose.yaml"), optionsCompose)
	for name, body := range extra {
		mustWrite(t, filepath.Join(sourceDir, name), body)
	}
	mustChown(t, filepath.Join(sourceDir, "data"), bindOwnerUID, bindOwnerGID)
	mustChown(t, filepath.Join(root, "volumes", "demo_dbdata"), volOwnerUID, volOwnerGID)
	exporter := newTestExporter(root, source)
	exported, err := exporter.Export(context.Background(), "demo", sourceDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), exported.Archive, dest, DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	// The restore runs against a fresh daemon: the images are in the bundle and
	// the volume does not exist yet.
	docker := newFakeRestoreDocker(t)
	for ref, image := range source.images {
		docker.loadTags[ref] = image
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
	return &optionsFixture{restoreFixture: fixture, root: root, sourceDir: sourceDir}
}

func mustChown(t *testing.T, root string, uid, gid int) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		return os.Lchown(path, uid, gid)
	})
	if err != nil {
		t.Fatalf("chown %s: %v", root, err)
	}
}

// probeRecorder answers from a fixed busy set and remembers what was probed.
type probeRecorder struct {
	busy map[int]bool
	seen []int
}

func newProbe(busy ...int) *probeRecorder {
	probe := &probeRecorder{busy: map[int]bool{}}
	for _, port := range busy {
		probe.busy[port] = true
	}
	return probe
}

func (p *probeRecorder) probe(_ string, port int, _ string) error {
	p.seen = append(p.seen, port)
	if p.busy[port] {
		return errors.New("address already in use")
	}
	return nil
}

func (p *probeRecorder) probed(port int) bool {
	for _, seen := range p.seen {
		if seen == port {
			return true
		}
	}
	return false
}

func fileOwner(t *testing.T, path string) (int, int) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("%s: no stat_t", path)
	}
	return int(stat.Uid), int(stat.Gid)
}

func wantOwner(t *testing.T, path string, uid, gid int) {
	t.Helper()
	gotUID, gotGID := fileOwner(t, path)
	if gotUID != uid || gotGID != gid {
		t.Fatalf("%s owned %d:%d, want %d:%d", path, gotUID, gotGID, uid, gid)
	}
}

func findConflict(conflicts []protocol.DockerBackupConflict, kind string) *protocol.DockerBackupConflict {
	for i := range conflicts {
		if conflicts[i].Kind == kind {
			return &conflicts[i]
		}
	}
	return nil
}

func TestRestorePortConflictReportsCurrentPorts(t *testing.T) {
	fixture := newOptionsFixture(t)
	probe := newProbe(8090)
	fixture.restorer.PortProbe = probe.probe
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	conflict := findConflict(result.Conflicts, "port")
	if conflict == nil || conflict.Name != "0.0.0.0:8090/tcp" {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	if len(conflict.Ports) != 1 || conflict.Ports[0].Service != "web" ||
		conflict.Ports[0].Port != 8090 || conflict.Ports[0].Container != "80" {
		t.Fatalf("conflict ports = %+v", conflict.Ports)
	}
	if !strings.Contains(conflict.Detail, "port_overrides") {
		t.Fatalf("detail = %q", conflict.Detail)
	}
	if len(result.PublishedPorts) != 2 {
		t.Fatalf("published ports = %+v", result.PublishedPorts)
	}
	if _, statErr := os.Stat(fixture.projectDir()); !os.IsNotExist(statErr) {
		t.Fatal("the project directory was created despite the port conflict")
	}
	if probe.probed(8443) != true {
		t.Fatal("the free port was not probed")
	}
}

func TestRestorePortOverrideProceeds(t *testing.T) {
	fixture := newOptionsFixture(t)
	probe := newProbe(8090)
	fixture.restorer.PortProbe = probe.probe
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{PortOverrides: []protocol.DockerBackupPortOverride{
			{Service: "web", Old: "8090", New: "18090"},
		}})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	body, readErr := os.ReadFile(filepath.Join(fixture.projectDir(), composeMainFile))
	if readErr != nil {
		t.Fatal(readErr)
	}
	want := strings.Replace(optionsCompose, `"8090:80"`, `"18090:80"`, 1)
	if string(body) != want {
		t.Fatalf("restored compose =\n%s\nwant\n%s", body, want)
	}
	staged, readErr := os.ReadFile(filepath.Join(fixture.bundle.ExtractDir, "compose", composeMainFile))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(staged) != optionsCompose {
		t.Fatal("the staged bundle file was modified")
	}
	if probe.probed(8090) {
		t.Fatal("the overridden port was still probed")
	}
	if !probe.probed(18090) {
		t.Fatal("the new port was not probed")
	}
	if len(result.PortChanges) != 1 {
		t.Fatalf("port changes = %+v", result.PortChanges)
	}
	change := result.PortChanges[0]
	if change.Service != "web" || change.Old != "8090" || change.New != "18090" ||
		change.Container != "80" || change.File != composeMainFile {
		t.Fatalf("port change = %+v", change)
	}
}

func TestRestoreRejectsBusyOverridePort(t *testing.T) {
	fixture := newOptionsFixture(t)
	probe := newProbe(18090)
	fixture.restorer.PortProbe = probe.probe
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{PortOverrides: []protocol.DockerBackupPortOverride{
			{Service: "web", Old: "8090", New: "18090"},
		}})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	conflict := findConflict(result.Conflicts, "port")
	if conflict == nil || conflict.Name != "0.0.0.0:18090/tcp" ||
		!strings.Contains(conflict.Detail, "改写后") {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	if _, statErr := os.Stat(fixture.projectDir()); !os.IsNotExist(statErr) {
		t.Fatal("the project directory was created despite the conflict")
	}
}

func TestRestoreRejectsInvalidPortOverride(t *testing.T) {
	fixture := newOptionsFixture(t)
	for _, override := range []protocol.DockerBackupPortOverride{
		{Service: "web", Old: "8090", New: "0"},
		{Service: "web", Old: "8090", New: "70000"},
		{Service: "web", Old: "9999", New: "18090"},
		{Service: "nope", Old: "8090", New: "18090"},
		{File: "compose.yml", Old: "8090", New: "18090"},
	} {
		_, err := fixture.restorer.Restore(context.Background(), fixture.bundle,
			RestoreOptions{PortOverrides: []protocol.DockerBackupPortOverride{override}})
		if !isInvalid(err) {
			t.Fatalf("%+v: error = %v", override, err)
		}
	}
	if _, statErr := os.Stat(fixture.projectDir()); !os.IsNotExist(statErr) {
		t.Fatal("an invalid override wrote a project directory")
	}
}

// TestRestoreOverrideFilePorts proves the preflight reads every compose side
// file, and that an override names the file it rewrites.
func TestRestoreOverrideFilePorts(t *testing.T) {
	const overrideFile = "compose.override.yaml"
	fixture := newOptionsFixtureWith(t, map[string]string{
		overrideFile: "services:\n  web:\n    ports:\n      - \"8091:81\"\n",
	})
	probe := newProbe(8091)
	fixture.restorer.PortProbe = probe.probe
	result, err := fixture.restorer.Restore(context.Background(), fixture.bundle, RestoreOptions{})
	if dockerctl.CodeOf(err) != protocol.CodeDockerBackupConflict {
		t.Fatalf("error = %v", err)
	}
	conflict := findConflict(result.Conflicts, "port")
	if conflict == nil || conflict.Name != "0.0.0.0:8091/tcp" ||
		len(conflict.Ports) != 1 || conflict.Ports[0].File != overrideFile {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
	result, err = fixture.restorer.Restore(context.Background(), fixture.bundle,
		RestoreOptions{PortOverrides: []protocol.DockerBackupPortOverride{
			{File: overrideFile, Service: "web", Old: "8091", New: "18091"},
		}})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	body, readErr := os.ReadFile(filepath.Join(fixture.projectDir(), overrideFile))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(body), `"18091:81"`) || strings.Contains(string(body), `"8091:81"`) {
		t.Fatalf("override file = %s", body)
	}
	main, readErr := os.ReadFile(filepath.Join(fixture.projectDir(), composeMainFile))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(main) != optionsCompose {
		t.Fatal("the unplanned compose file was rewritten")
	}
	if len(result.PortChanges) != 1 || result.PortChanges[0].File != overrideFile {
		t.Fatalf("port changes = %+v", result.PortChanges)
	}
}
