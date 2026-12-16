package dockerbackup

// Standalone-container export tests: raw env survives into the bundle, the
// generated compose is a valid project the existing importer accepts, absolute
// binds are copied and rewritten, named and anonymous volumes keep their Docker
// names, and the container is stopped around the read and restarted after
// publication.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeContainerDocker struct {
	*fakeDocker
	spec       dockerctl.ContainerBackupSpec
	running    bool
	events     []string
	inspectErr error
	stopErr    error
	startErr   error
	onStart    func() error
}

func (f *fakeContainerDocker) InspectContainerBackup(_ context.Context,
	id string) (dockerctl.ContainerBackupSpec, error) {
	f.events = append(f.events, "inspect:"+id)
	if f.inspectErr != nil {
		return dockerctl.ContainerBackupSpec{}, f.inspectErr
	}
	spec := f.spec
	spec.Running = f.running
	if f.running {
		spec.State = "running"
	} else {
		spec.State = "exited"
	}
	return spec, nil
}

func (f *fakeContainerDocker) Lifecycle(_ context.Context, action,
	id string) (protocol.DockerContainerAction, error) {
	f.events = append(f.events, action+":"+id)
	switch action {
	case protocol.DockerActionStop:
		if f.stopErr != nil {
			return protocol.DockerContainerAction{}, f.stopErr
		}
		f.running = false
	case protocol.DockerActionStart:
		if f.onStart != nil {
			if err := f.onStart(); err != nil {
				return protocol.DockerContainerAction{}, err
			}
		}
		if f.startErr != nil {
			return protocol.DockerContainerAction{}, f.startErr
		}
		f.running = true
	}
	return protocol.DockerContainerAction{ID: id, Action: action}, nil
}

type containerFixture struct {
	root      string
	docker    *fakeContainerDocker
	exporter  *ContainerExporter
	bindDir   string
	bindFile  string
	volumeDir string
	anonDir   string
}

func newContainerFixture(t *testing.T) *containerFixture {
	t.Helper()
	root := t.TempDir()
	bindDir := filepath.Join(root, "srv", "app")
	bindFile := filepath.Join(root, "srv", "app.conf")
	volumeDir := filepath.Join(root, "volumes", "webdata")
	anonDir := filepath.Join(root, "volumes", "anonvol123")
	mustWrite(t, filepath.Join(bindDir, "hello.txt"), "hello bind\n")
	mustWrite(t, bindFile, "mode=prod\n")
	mustWrite(t, filepath.Join(volumeDir, "db.txt"), "hello volume\n")
	mustWrite(t, filepath.Join(anonDir, "cache.txt"), "hello anon\n")
	if err := os.Chmod(filepath.Join(bindDir, "hello.txt"), 0o640); err != nil {
		t.Fatal(err)
	}
	imageID := "sha256:" + strings.Repeat("a", 64)
	docker := &fakeContainerDocker{
		fakeDocker: &fakeDocker{
			images: map[string]dockerctl.ImageInfo{
				"busybox:1.36": {ID: imageID, RepoTags: []string{"busybox:1.36"},
					RepoDigests: []string{"busybox@sha256:" + strings.Repeat("b", 64)},
					OS:          "linux", Architecture: "amd64"},
				"busybox:latest": {ID: imageID, RepoTags: []string{"busybox:latest"},
					RepoDigests: []string{"busybox@sha256:" + strings.Repeat("b", 64)},
					OS:          "linux", Architecture: "amd64"},
			},
			tars: map[string]string{"busybox:1.36": "container-image-tar",
				"busybox:latest": "container-image-tar"},
			volumes: map[string]protocol.DockerVolume{
				"webdata":    {Name: "webdata", Driver: "local", Mountpoint: volumeDir},
				"anonvol123": {Name: "anonvol123", Driver: "local", Mountpoint: anonDir},
			},
		},
		running: true,
	}
	docker.spec = fixtureContainerSpec(imageID, bindDir, bindFile)

	at := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	exporter := &ContainerExporter{
		Docker: docker, BackupRoot: filepath.Join(root, "docker", "backups", "containers"),
		Now: func() time.Time { return at }, Hostname: "node-a", PanelVersion: "0.2.0",
		Arch: "amd64", DockerVersion: func(context.Context) (string, error) { return "27.0.0", nil },
	}
	return &containerFixture{root: root, docker: docker, exporter: exporter,
		bindDir: bindDir, bindFile: bindFile, volumeDir: volumeDir, anonDir: anonDir}
}

func fixtureContainerSpec(imageID, bindDir, bindFile string) dockerctl.ContainerBackupSpec {
	return dockerctl.ContainerBackupSpec{
		ID: "sha256:" + strings.Repeat("c", 64), Name: "webapp",
		ImageID: imageID, Image: "busybox:1.36", Platform: "linux/amd64",
		Running:    true,
		Config:     fixtureContainerConfig(),
		HostConfig: fixtureContainerHostConfig(),
		Mounts: []dockerctl.ContainerBackupMount{
			{Type: "volume", Name: "webdata", Destination: "/data", RW: true, Mode: "z"},
			{Type: "volume", Name: "anonvol123", Destination: "/anon", RW: true},
			{Type: "bind", Source: bindDir, Destination: "/app", RW: false},
			{Type: "bind", Source: bindFile, Destination: "/etc/app.conf", RW: true,
				Propagation: "rshared"},
			{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", RW: true},
		},
		Networks: []dockerctl.ContainerBackupNetwork{
			{Name: "appnet", NetworkID: "net1", IPAddress: "172.20.0.5"},
		},
	}
}

func fixtureContainerConfig() dockerctl.ContainerBackupConfig {
	return dockerctl.ContainerBackupConfig{
		Env:        []string{"SECRET_TOKEN=raw-secret", "PATH=/usr/bin:/bin"},
		Cmd:        []string{"sleep", "infinity"},
		Entrypoint: []string{"/entry.sh"},
		User:       "1000:1000", WorkingDir: "/app", Hostname: "webapp-host",
		ExposedPorts: []string{"7070/tcp", "8080/tcp", "9090/udp"},
		Labels:       map[string]string{"app": "shop", "com.docker.compose.project": "legacy"},
		StopSignal:   "SIGTERM", StopTimeout: intPointer(15), OpenStdin: true, Tty: true,
		Healthcheck: &dockerctl.ContainerBackupHealthcheck{
			Test: []string{"CMD-SHELL", "wget -qO- localhost"}, Interval: int64(30 * time.Second),
			Timeout: int64(5 * time.Second), Retries: 3,
		},
	}
}

func fixtureContainerHostConfig() dockerctl.ContainerBackupHostConfig {
	return dockerctl.ContainerBackupHostConfig{
		PortBindings: map[string][]dockerctl.ContainerBackupPortBinding{
			"8080/tcp": {{HostIP: "127.0.0.1", HostPort: "18080"}},
			"9090/udp": {{}},
		},
		RestartPolicy: dockerctl.ContainerBackupRestartPolicy{
			Name: "on-failure", MaximumRetryCount: 3,
		},
		Memory: 536870912, NanoCPUs: 1500000000, CPUShares: 512,
		PidsLimit: int64Pointer(100), CapAdd: []string{"NET_ADMIN"},
		CapDrop:    []string{"ALL"},
		Devices:    []dockerctl.ContainerBackupDevice{{PathOnHost: "/dev/fuse", CgroupPermissions: "rwm"}},
		Privileged: true, SecurityOpt: []string{"no-new-privileges:true"},
		Tmpfs: map[string]string{"/run": "rw,noexec"}, ReadonlyRoot: true,
		NetworkMode: "appnet", VolumesFrom: []string{"other"}, Links: []string{"db:db"},
		PidMode: "host", IpcMode: "host", ExtraHosts: []string{"db:10.0.0.2"},
		DNS: []string{"1.1.1.1"}, LogDriver: "journald", AutoRemove: true, Runtime: "runc",
	}
}

func intPointer(value int) *int       { return &value }
func int64Pointer(value int64) *int64 { return &value }

func TestGeneratedContainerComposeOmitsNullCommand(t *testing.T) {
	var unsupported []string
	doc := buildContainerComposeDoc(dockerctl.ContainerBackupSpec{
		Name: "plain", Image: "busybox:1.36",
	}, nil, &unsupported)
	service := doc.Services[containerServiceName("plain")]
	if service.Command != nil || service.Entrypoint != nil {
		t.Fatalf("null command/entrypoint became empty: %+v", service)
	}
	body, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "command:") || strings.Contains(string(body), "entrypoint:") {
		t.Fatalf("compose carries an empty command/entrypoint:\n%s", body)
	}
}

func TestExportContainerBundleLayout(t *testing.T) {
	fixture := newContainerFixture(t)
	archive := filepath.Join(fixture.exporter.BackupRoot, "webapp", "20261212-120000.tar.gz")
	fixture.docker.onStart = func() error {
		if _, err := os.Stat(archive); err != nil {
			return errors.New("restart ran before the archive was published")
		}
		return nil
	}
	result, err := fixture.exporter.ExportContainer(context.Background(), "webapp",
		ExportOptions{Stop: true})
	if err != nil {
		t.Fatalf("ExportContainer: %v", err)
	}
	assertContainerManifest(t, result.Manifest)
	entries := readArchive(t, result.Archive)
	doc := decodeGeneratedCompose(t, entries["compose/compose.yaml"])
	assertGeneratedService(t, doc)
	assertContainerVolumeAndBindEntries(t, fixture, result.Manifest, entries)
	assertContainerStopCycle(t, fixture.docker)
	assertContainerBackupTreeClean(t, fixture, result)
	if got, err := fixture.exporter.ArchivePath("webapp", result.Name); err != nil ||
		got != result.Archive {
		t.Fatalf("ArchivePath = %q err=%v", got, err)
	}
}

func assertContainerManifest(t *testing.T, manifest protocol.DockerBackupManifest) {
	t.Helper()
	if manifest.Kind != protocol.DockerBackupKindContainer ||
		manifest.ContainerName != "webapp" || manifest.Project != "webapp" {
		t.Fatalf("manifest = %+v", manifest)
	}
	if !manifest.Consistent || manifest.Source.Arch != "amd64" ||
		len(manifest.Services) != 1 || manifest.Services[0] != "webapp" {
		t.Fatalf("manifest facts = %+v", manifest)
	}
	if len(manifest.Images) != 1 || manifest.Images[0].Ref != "busybox:1.36" ||
		len(manifest.Volumes) != 2 || len(manifest.Binds) != 2 {
		t.Fatalf("images/volumes/binds = %+v / %+v / %+v",
			manifest.Images, manifest.Volumes, manifest.Binds)
	}
	for _, bind := range manifest.Binds {
		if bind.Source != "./binds/0" && bind.Source != "./binds/1" {
			t.Fatalf("bind source = %q", bind.Source)
		}
	}
	if !contains(manifest.Warnings, "已停止容器") ||
		!contains(manifest.Warnings, "未脱敏") {
		t.Fatalf("warnings = %v", manifest.Warnings)
	}
	for _, needle := range []string{
		"docker.sock", "VolumesFrom", "Links", "PidMode", "IpcMode", "ExtraHosts",
		"自定义 DNS", "日志驱动 journald", "AutoRemove", "Runtime", "OpenStdin",
		"Tty", "自定义网络", "挂载选项 z", "传播属性 rshared",
	} {
		if !contains(manifest.Unsupported, needle) {
			t.Fatalf("unsupported misses %q: %v", needle, manifest.Unsupported)
		}
	}
}

func decodeGeneratedCompose(t *testing.T, body []byte) containerComposeDoc {
	t.Helper()
	if len(body) == 0 {
		t.Fatal("compose/compose.yaml missing from archive")
	}
	var doc containerComposeDoc
	if err := yaml.Unmarshal(body, &doc); err != nil {
		t.Fatalf("generated compose is invalid: %v\n%s", err, body)
	}
	return doc
}

func assertGeneratedService(t *testing.T, doc containerComposeDoc) {
	t.Helper()
	service, ok := doc.Services["webapp"]
	if !ok {
		t.Fatalf("services = %+v", doc.Services)
	}
	if service.ContainerName != "webapp" || service.Image != "busybox:1.36" ||
		service.User != "1000:1000" || service.WorkingDir != "/app" {
		t.Fatalf("service = %+v", service)
	}
	if service.Command == nil || len(*service.Command) != 2 ||
		service.Entrypoint == nil || (*service.Entrypoint)[0] != "/entry.sh" {
		t.Fatalf("command/entrypoint = %+v / %+v", service.Command, service.Entrypoint)
	}
	if len(service.Environment) != 2 || service.Environment[0] != "SECRET_TOKEN=raw-secret" {
		t.Fatalf("environment was altered: %v", service.Environment)
	}
	if service.Restart != "on-failure:3" || service.MemLimit != 536870912 ||
		service.CPUs != 1.5 || service.PidsLimit != 100 || service.CPUShares != 512 {
		t.Fatalf("restart/resources = %+v", service)
	}
	if !service.Privileged || !service.ReadOnly || len(service.CapAdd) != 1 ||
		len(service.Devices) != 1 || service.StopSignal != "SIGTERM" ||
		service.StopGrace != "15s" {
		t.Fatalf("hardening = %+v", service)
	}
	if len(service.Tmpfs) != 1 || service.Tmpfs[0] != "/run:rw,noexec" {
		t.Fatalf("tmpfs = %v", service.Tmpfs)
	}
	if len(service.Ports) != 2 || service.Ports[0] != "127.0.0.1:18080:8080/tcp" ||
		service.Ports[1] != "9090/udp" || len(service.Expose) != 1 ||
		service.Expose[0] != "7070/tcp" {
		t.Fatalf("ports=%v expose=%v", service.Ports, service.Expose)
	}
	if service.Healthcheck == nil || service.Healthcheck.Interval != "30s" ||
		service.Healthcheck.Retries != 3 {
		t.Fatalf("healthcheck = %+v", service.Healthcheck)
	}
	if len(service.Networks) != 1 || service.Networks[0] != "appnet" ||
		doc.Networks["appnet"].External != true {
		t.Fatalf("networks = %v / %+v", service.Networks, doc.Networks)
	}
	if doc.Volumes["webdata"].Name != "webdata" ||
		doc.Volumes["anonvol123"].Name != "anonvol123" {
		t.Fatalf("volumes = %+v", doc.Volumes)
	}
	if _, ok := service.Labels["com.docker.compose.project"]; ok ||
		service.Labels["app"] != "shop" {
		t.Fatalf("labels = %+v", service.Labels)
	}
}

func assertContainerVolumeAndBindEntries(t *testing.T, fixture *containerFixture,
	manifest protocol.DockerBackupManifest, entries map[string][]byte) {
	t.Helper()
	var volumeArchive, anonArchive string
	for _, volume := range manifest.Volumes {
		switch volume.Name {
		case "webdata":
			volumeArchive = volume.Archive
		case "anonvol123":
			anonArchive = volume.Archive
		}
	}
	if body := readGzipTar(t, entries[volumeArchive])["db.txt"]; string(body) != "hello volume\n" {
		t.Fatalf("named volume bytes = %q", body)
	}
	if body := readGzipTar(t, entries[anonArchive])["cache.txt"]; string(body) != "hello anon\n" {
		t.Fatalf("anonymous volume bytes = %q", body)
	}
	if body := entries["binds/binds/0/hello.txt"]; string(body) != "hello bind\n" {
		t.Fatalf("bind dir bytes = %q", body)
	}
	if body := entries["binds/binds/1"]; string(body) != "mode=prod\n" {
		t.Fatalf("file bind bytes = %q", body)
	}
}

func assertContainerStopCycle(t *testing.T, docker *fakeContainerDocker) {
	t.Helper()
	stops, starts := 0, 0
	for _, event := range docker.events {
		switch {
		case strings.HasPrefix(event, protocol.DockerActionStop+":"):
			stops++
		case strings.HasPrefix(event, protocol.DockerActionStart+":"):
			starts++
		}
	}
	if stops != 1 || starts != 1 {
		t.Fatalf("events = %v", docker.events)
	}
}

func assertContainerBackupTreeClean(t *testing.T, fixture *containerFixture, result Result) {
	t.Helper()
	dir := filepath.Dir(result.Archive)
	children, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(children) != 1 || children[0].Name() != result.Name {
		t.Fatalf("temporary staging survived: %v", children)
	}
	if _, err := os.Stat(fixture.bindDir); err != nil {
		t.Fatalf("source bind was moved: %v", err)
	}
}
