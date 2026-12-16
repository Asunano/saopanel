package dockerbackup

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

func TestExportNamesArePathSafe(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := exporter.ArchivePath("demo", result.Name); err != nil {
		t.Fatalf("valid archive: %v", err)
	}
	for _, tc := range []struct {
		project, name string
	}{
		{"../demo", result.Name},
		{"demo", "../" + result.Name},
		{"demo", "a/" + result.Name},
		{"demo", "a\\" + result.Name},
		{"demo", ".."},
		{"demo", "x.tar.gz"},
		{"demo", result.Name + ".extra"},
	} {
		if _, err := exporter.ArchivePath(tc.project, tc.name); err == nil {
			t.Fatalf("ArchivePath(%q,%q) accepted", tc.project, tc.name)
		}
	}
	if _, err := exporter.ArchivePath("missing", result.Name); !errors.Is(err, ErrArchiveNotFound) {
		t.Fatalf("missing project error = %v", err)
	}
}

func TestExportSameSecondDoesNotOverwrite(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	first, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Name == second.Name || second.Name != "20261212-101755-1.tar.gz" {
		t.Fatalf("names = %q and %q", first.Name, second.Name)
	}
	if _, err := os.Stat(first.Archive); err != nil {
		t.Fatalf("first archive gone: %v", err)
	}
}

func TestExportPluginVolumeIsUnsupportedNotFatal(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	docker.volumes["demo_dbdata"] = protocol.DockerVolume{
		Name: "demo_dbdata", Driver: "nfs", Mountpoint: filepath.Join(root, "nfs"),
	}
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("plugin volume must not abort export: %v", err)
	}
	if len(result.Manifest.Volumes) != 0 {
		t.Fatalf("volumes = %+v", result.Manifest.Volumes)
	}
	if !contains(result.Manifest.Unsupported, "nfs driver") {
		t.Fatalf("unsupported = %v", result.Manifest.Unsupported)
	}
}

func TestExportRejectsSymlinkedBindOutsideProject(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	outside := filepath.Join(root, "outside")
	if err := os.Symlink(outside, filepath.Join(projectDir, "linked")); err != nil {
		t.Skipf("symlink: %v", err)
	}
	body := `services:
  web:
    image: busybox:1.36
    volumes:
      - ./linked:/linked
`
	if err := os.WriteFile(filepath.Join(projectDir, "compose.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Manifest.Binds) != 0 {
		t.Fatalf("symlinked bind packed: %+v", result.Manifest.Binds)
	}
	if !contains(result.Manifest.Warnings, "项目目录之外") {
		t.Fatalf("warnings = %v", result.Manifest.Warnings)
	}
}

func TestExportBadProjectDir(t *testing.T) {
	root, _, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	for _, dir := range []string{"", "relative", filepath.Join(root, "does-not-exist")} {
		if _, err := exporter.Export(context.Background(), "demo", dir, ExportOptions{}); err == nil {
			t.Fatalf("Export with %q accepted", dir)
		}
	}
}

func TestArchiveNameGrammarAcceptsOnlyPlainOrEncrypted(t *testing.T) {
	for _, name := range []string{
		"20261212-101755.tar.gz",
		"20261212-101755-1.tar.gz",
		"20261212-101755.tar.gz.enc",
		"20261212-101755-2.tar.gz.enc",
	} {
		if !ValidArchiveName(name) {
			t.Fatalf("ValidArchiveName(%q) = false", name)
		}
	}
	for _, name := range []string{
		"", ".", "..", "x.tar.gz", "20261212-101755.tar", "20261212-101755.zip",
		"20261212-101755.tar.gz.enc.enc", "20261212-101755.tar.gz.enc.tar.gz",
		"20261212-101755.tar.gz.extra", "20261212-101755-1234.tar.gz",
		"../20261212-101755.tar.gz.enc", "20261212-101755.tar.gz.enc/",
	} {
		if ValidArchiveName(name) {
			t.Fatalf("ValidArchiveName(%q) = true", name)
		}
	}
}

func TestParseComposePlanNamedVolumeAndAnonymous(t *testing.T) {
	plan, err := parseComposePlan(`services:
  db:
    image: postgres:16
    volumes:
      - data:/var/lib/postgresql/data
      - /tmp
  app:
    build: .
    volumes:
      - type: volume
        source: cache
        target: /cache
volumes:
  data:
    name: custom-data
  cache: {}
`, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.images) != 1 || plan.images[0] != "postgres:16" {
		t.Fatalf("images = %v", plan.images)
	}
	names := map[string]bool{}
	for _, vol := range plan.volumes {
		names[vol.Name] = true
	}
	if len(plan.volumes) != 2 || !names["custom-data"] || !names["demo_cache"] {
		t.Fatalf("volumes = %+v", plan.volumes)
	}
	if !strings.Contains(strings.Join(plan.unsupported, ","), "build") ||
		!strings.Contains(strings.Join(plan.unsupported, ","), "匿名卷") {
		t.Fatalf("unsupported = %v", plan.unsupported)
	}
}

func TestParseComposePlanOverlappingBinds(t *testing.T) {
	plan, err := parseComposePlan(`services:
  web:
    image: busybox:1.36
    volumes:
      - ./data:/data
      - ./data/db:/db
  db:
    image: busybox:1.36
    volumes:
      - ./data/db:/first
      - ./data:/data
`, "demo")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, bind := range plan.binds {
		sources = append(sources, bind.Source)
	}
	if strings.Join(sources, ",") != "./data" {
		t.Fatalf("binds = %v", sources)
	}
	joined := strings.Join(plan.unsupported, "|")
	for _, needle := range []string{"./data/db 与 ./data 重叠", "./data 已覆盖 ./data/db"} {
		if !strings.Contains(joined, needle) {
			t.Fatalf("unsupported misses %q: %v", needle, plan.unsupported)
		}
	}
}

func TestContainerExportResolvesBindSourceBeforeFiltering(t *testing.T) {
	root := t.TempDir()
	socket := filepath.Join(root, "run", "docker.sock")
	mustWrite(t, socket, "not a socket\n")
	link := filepath.Join(root, "sock")
	if err := os.Symlink(socket, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	app := filepath.Join(root, "app")
	mustWrite(t, filepath.Join(app, "hello.txt"), "hello\n")
	appLink := filepath.Join(root, "app-link")
	if err := os.Symlink(app, appLink); err != nil {
		t.Skipf("symlink: %v", err)
	}
	var warnings, unsupported []string
	dir := t.TempDir()
	socketMount := dockerctl.ContainerBackupMount{
		Type: "bind", Source: link, Destination: "/var/run/docker.sock", RW: true}
	if _, ok, err := prepareBindMount(context.Background(), dir, socketMount, 0,
		"/var/run/docker.sock", &warnings, &unsupported); err != nil || ok {
		t.Fatalf("a symlink to docker.sock was accepted: ok=%v err=%v", ok, err)
	}
	if !contains(unsupported, "宿主关键路径") {
		t.Fatalf("unsupported = %v", unsupported)
	}
	appMount := dockerctl.ContainerBackupMount{
		Type: "bind", Source: appLink, Destination: "/app", RW: true}
	if _, ok, err := prepareBindMount(context.Background(), dir, appMount, 1,
		"/app", &warnings, &unsupported); err != nil || !ok {
		t.Fatalf("a symlink to an ordinary directory was refused: ok=%v err=%v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "binds", "1", "hello.txt")); err != nil {
		t.Fatalf("copied bind: %v", err)
	}
}
