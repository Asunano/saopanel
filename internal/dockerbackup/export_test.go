package dockerbackup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

type fakeDocker struct {
	images  map[string]dockerctl.ImageInfo
	tars    map[string]string
	volumes map[string]protocol.DockerVolume
}

func (f *fakeDocker) InspectImage(_ context.Context, ref string) (dockerctl.ImageInfo, error) {
	info, ok := f.images[ref]
	if !ok {
		return dockerctl.ImageInfo{}, dockerctl.Coded(protocol.CodeDockerImageNotFound, "missing")
	}
	return info, nil
}

func (f *fakeDocker) ExportImage(_ context.Context, ref, dest string) (int64, error) {
	body, ok := f.tars[ref]
	if !ok {
		return 0, dockerctl.Coded(protocol.CodeDockerImageNotFound, "missing")
	}
	if err := os.WriteFile(dest, []byte(body), 0o600); err != nil {
		return 0, err
	}
	return int64(len(body)), nil
}

func (f *fakeDocker) InspectVolume(_ context.Context, name string) (protocol.DockerVolume, error) {
	vol, ok := f.volumes[name]
	if !ok {
		return protocol.DockerVolume{}, dockerctl.Coded(protocol.CodeDockerContainerNotFound, "missing")
	}
	return vol, nil
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newExportFixture(t *testing.T) (string, string, *fakeDocker) {
	t.Helper()
	root := t.TempDir()
	projectDir := filepath.Join(root, "docker", "compose", "demo")
	data := filepath.Join(projectDir, "data")
	volumeDir := filepath.Join(root, "volumes", "demo_dbdata")
	outside := filepath.Join(root, "outside")
	mustWrite(t, filepath.Join(data, "hello.txt"), "hello bind\n")
	mustWrite(t, filepath.Join(volumeDir, "db.txt"), "hello volume\n")
	mustWrite(t, filepath.Join(outside, "secret.txt"), "do not pack\n")
	mustWrite(t, filepath.Join(projectDir, "compose.yaml"), `services:
  web:
    image: busybox:1.36
    volumes:
      - ./data:/data
  worker:
    image: busybox:latest
    volumes:
      - dbdata:/var/lib/db
      - ../outside:/outside
volumes:
  dbdata: {}
`)
	mustWrite(t, filepath.Join(projectDir, ".env"), "SECRET=one\n")
	id := "sha256:" + strings.Repeat("a", 64)
	docker := &fakeDocker{
		images: map[string]dockerctl.ImageInfo{
			"busybox:1.36": {ID: id, RepoTags: []string{"busybox:1.36"},
				RepoDigests: []string{"busybox@sha256:" + strings.Repeat("b", 64)},
				OS:          "linux", Architecture: "amd64"},
			"busybox:latest": {ID: id, RepoTags: []string{"busybox:latest"},
				RepoDigests: []string{"busybox@sha256:" + strings.Repeat("b", 64)},
				OS:          "linux", Architecture: "amd64"},
		},
		tars: map[string]string{"busybox:1.36": "image-tar-bytes", "busybox:latest": "image-tar-bytes"},
		volumes: map[string]protocol.DockerVolume{
			"demo_dbdata": {Name: "demo_dbdata", Driver: "local", Mountpoint: volumeDir},
		},
	}
	return root, projectDir, docker
}

func newTestExporter(root string, docker DockerAPI) *Exporter {
	at := time.Date(2026, 12, 12, 10, 17, 55, 0, time.UTC)
	return &Exporter{
		Docker: docker, BackupRoot: filepath.Join(root, "docker", "backups", "projects"),
		Now: func() time.Time { return at }, Hostname: "node-a",
		PanelVersion: "0.2.0", Arch: "amd64",
		DockerVersion: func(context.Context) (string, error) { return "27.0.0", nil },
	}
}

func readArchive(t *testing.T, path string) map[string][]byte {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(header.Name, "/") || strings.Contains(header.Name, "..") {
			t.Fatalf("unsafe archive entry %q", header.Name)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[header.Name] = body
	}
	return out
}

func sha(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func TestExportDefaultComposeImageBindAndVolume(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	if result.Name != "20261212-101755.tar.gz" {
		t.Fatalf("name = %q", result.Name)
	}
	if _, err := os.Stat(result.Archive); err != nil {
		t.Fatalf("archive: %v", err)
	}
	assertDemoManifest(t, result.Manifest)
	assertDemoArchive(t, result, result.Manifest)
}

func assertDemoManifest(t *testing.T, manifest protocol.DockerBackupManifest) {
	t.Helper()
	if manifest.Format != protocol.DockerBackupFormatV1 || manifest.Project != "demo" ||
		manifest.Source.Hostname != "node-a" || manifest.Source.Arch != "amd64" ||
		manifest.Source.DockerVersion != "27.0.0" || manifest.Consistent {
		t.Fatalf("manifest = %+v", manifest)
	}
	if len(manifest.Services) != 2 || manifest.Services[0] != "web" || manifest.Services[1] != "worker" {
		t.Fatalf("services = %v", manifest.Services)
	}
	if len(manifest.Images) != 1 || len(manifest.Images[0].Refs) != 2 {
		t.Fatalf("images = %+v", manifest.Images)
	}
	if manifest.Images[0].Digest != "sha256:"+strings.Repeat("b", 64) ||
		manifest.Images[0].Platform != "linux/amd64" {
		t.Fatalf("image metadata = %+v", manifest.Images[0])
	}
	if len(manifest.Volumes) != 1 || manifest.Volumes[0].Name != "demo_dbdata" ||
		manifest.Volumes[0].Driver != "local" {
		t.Fatalf("volumes = %+v", manifest.Volumes)
	}
	if len(manifest.Binds) != 1 || manifest.Binds[0].Source != "./data" ||
		manifest.Binds[0].Files != 1 {
		t.Fatalf("binds = %+v", manifest.Binds)
	}
	if manifest.ComposeSHA256 == "" || len(manifest.Files) != 2 {
		t.Fatalf("files = %+v compose_sha=%q", manifest.Files, manifest.ComposeSHA256)
	}
	if !contains(manifest.Warnings, "在线导出") ||
		!contains(manifest.Unsupported, "越过项目目录") {
		t.Fatalf("warnings=%v unsupported=%v", manifest.Warnings, manifest.Unsupported)
	}
}

func assertDemoArchive(t *testing.T, result Result, manifest protocol.DockerBackupManifest) {
	t.Helper()
	entries := readArchive(t, result.Archive)
	for _, name := range []string{
		"manifest.json", "compose/compose.yaml", "compose/.env",
		manifest.Images[0].Archive, manifest.Volumes[0].Archive,
		"binds/data/hello.txt",
	} {
		if _, ok := entries[name]; !ok {
			t.Fatalf("archive misses %q (has %v)", name, keys(entries))
		}
	}
	if string(entries["binds/data/hello.txt"]) != "hello bind\n" {
		t.Fatalf("bind bytes = %q", entries["binds/data/hello.txt"])
	}
	if entries["manifest.json"] == nil || string(entries["binds/outside/secret.txt"]) != "" {
		t.Fatal("outside bind was packed")
	}
	if manifest.Images[0].SHA256 != sha(entries[manifest.Images[0].Archive]) {
		t.Fatal("image sha256 mismatch")
	}
	if manifest.Volumes[0].SHA256 != sha(entries[manifest.Volumes[0].Archive]) {
		t.Fatal("volume sha256 mismatch")
	}
	if manifest.Files[0].SHA256 != sha(entries["compose/compose.yaml"]) {
		t.Fatal("compose sha256 mismatch")
	}
	volumeFiles := readGzipTar(t, entries[manifest.Volumes[0].Archive])
	if string(volumeFiles["db.txt"]) != "hello volume\n" {
		t.Fatalf("volume tar = %v", keys(volumeFiles))
	}
}

func readGzipTar(t *testing.T, body []byte) map[string][]byte {
	t.Helper()
	gz, err := gzip.NewReader(strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	out := map[string][]byte{}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(tr)
		out[header.Name] = raw
	}
	return out
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}

func keys(values map[string][]byte) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	return out
}

func TestExportOverlappingBindsKeepAncestorOnly(t *testing.T) {
	for name, body := range map[string]string{
		"nested": "services:\n  web:\n    image: busybox:1.36\n" +
			"    volumes:\n      - ./data:/data\n      - ./data/db:/db\n",
		"root-and-child": "services:\n  web:\n    image: busybox:1.36\n" +
			"    volumes:\n      - .:/app\n      - ./data:/data\n",
	} {
		t.Run(name, func(t *testing.T) {
			root, projectDir, docker := newExportFixture(t)
			mustWrite(t, filepath.Join(projectDir, "compose.yaml"), body)
			mustWrite(t, filepath.Join(projectDir, "data", "db", "x.txt"), "nested\n")
			exporter := newTestExporter(root, docker)
			result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
			if err != nil {
				t.Fatalf("Export: %v", err)
			}
			if len(result.Manifest.Binds) != 1 {
				t.Fatalf("binds = %+v", result.Manifest.Binds)
			}
			if !contains(result.Manifest.Unsupported, "重叠") &&
				!contains(result.Manifest.Unsupported, "已覆盖") {
				t.Fatalf("unsupported = %v", result.Manifest.Unsupported)
			}
			if _, err := ReadBundle(context.Background(), result.Archive,
				filepath.Join(t.TempDir(), "extract"), DefaultLimits(), ""); err != nil {
				t.Fatalf("ReadBundle of the exported archive: %v", err)
			}
		})
	}
}

func TestExportNamesUnpackedReferencedFiles(t *testing.T) {
	root, projectDir, docker := newExportFixture(t)
	mustWrite(t, filepath.Join(projectDir, "compose.yaml"), `services:
  web:
    image: busybox:1.36
    env_file:
      - .env
      - ./env/prod.env
    extends:
      file: ./base.yaml
      service: base
    volumes:
      - ./data:/data
configs:
  app:
    file: ./conf/app.conf
secrets:
  db:
    file: ./secrets/db_password.txt
include:
  - ./extra.yaml
`)
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	for _, needle := range []string{
		"env_file ./env/prod.env", "extends 文件 ./base.yaml",
		"configs app 引用的文件 ./conf/app.conf",
		"secrets db 引用的文件 ./secrets/db_password.txt",
		"include 引用的 compose 文件 ./extra.yaml",
	} {
		if !contains(result.Manifest.Unsupported, needle) {
			t.Fatalf("unsupported misses %q: %v", needle, result.Manifest.Unsupported)
		}
	}
	if contains(result.Manifest.Unsupported, "env_file .env 未打包") {
		t.Fatalf("the packed .env was reported as missing: %v", result.Manifest.Unsupported)
	}
	if len(result.Manifest.Files) != 2 {
		t.Fatalf("files = %+v", result.Manifest.Files)
	}
}

func TestCheckBundleEntriesCountsWholeBundle(t *testing.T) {
	compose := []composeFile{{Name: composeMainFile}}
	images := []stagedImage{{}}
	volumes := []stagedVolume{{}}
	binds := []stagedBind{{Nodes: make([]archiveNode, 6)}, {Nodes: make([]archiveNode, 4)}}
	// manifest + one compose file + one image + one volume + 10 bind nodes.
	if err := checkBundleEntries(compose, images, volumes, binds, 14); err != nil {
		t.Fatalf("a bundle exactly at the budget was refused: %v", err)
	}
	err := checkBundleEntries(compose, images, volumes, binds, 13)
	if !isInvalid(err) || !strings.Contains(err.Error(), "超过上限") {
		t.Fatalf("a bundle over the budget was accepted: %v", err)
	}
}
