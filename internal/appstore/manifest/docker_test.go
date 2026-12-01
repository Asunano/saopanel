package manifest

import (
	"strings"
	"testing"
)

const dockerSample = `id: demo
name: Demo
version: 2.0.0
build: sao-r2
runtime: docker
docker:
  image: registry.example.com/demo:2.0.0
  container_name: saopanel-demo
  ports: ["127.0.0.1:18080:80/tcp", "8443:443"]
  volumes:
    - "{data}/www:/usr/share/nginx/html"
    - demo-data:/var/lib/demo:ro
  env:
    TZ: UTC
  restart: unless-stopped
  command: ["demo", "--serve"]
  healthcheck:
    cmd: ["wget", "-qO-", "http://127.0.0.1/"]
    interval_sec: 5
    timeout_sec: 2
    retries: 4
    start_period_sec: 8
  labels:
    com.example.role: edge
uninstall:
  keep: ["{data}", "demo-data"]
`

func TestDockerRuntimeManifest(t *testing.T) {
	m := load(t, dockerSample)
	if !m.IsDocker() || m.Docker == nil {
		t.Fatalf("runtime = %+v docker = %+v", m.Runtime, m.Docker)
	}
	if m.Docker.Image != "registry.example.com/demo:2.0.0" ||
		m.Docker.EffectiveContainerName(m.ID) != "saopanel-demo" {
		t.Fatalf("docker = %+v", m.Docker)
	}
	ports, err := m.Docker.ParsedPorts()
	if err != nil || len(ports) != 2 || ports[0].HostPort != 18080 ||
		ports[0].ContainerPort != 80 || ports[0].HostIP != "127.0.0.1" {
		t.Fatalf("ports = %+v err=%v", ports, err)
	}
	if got := m.Docker.PublishedPorts(); len(got) != 2 || got[0] != 8443 || got[1] != 18080 {
		t.Fatalf("published = %v", got)
	}
	volumes, err := m.Docker.ParsedVolumes()
	if err != nil || len(volumes) != 2 || !volumes[0].Bind || !volumes[1].ReadOnly {
		t.Fatalf("volumes = %+v err=%v", volumes, err)
	}
	test := m.Docker.Healthcheck.NormalizedTest()
	if len(test) != 4 || test[0] != "CMD" {
		t.Fatalf("health test = %v", test)
	}
	if err := m.Compatible("arm64"); err != nil {
		t.Fatalf("docker image should be architecture-agnostic: %v", err)
	}
	if err := m.ValidateUninstallPlan(); err != nil {
		t.Fatalf("empty remove list should be allowed for docker: %v", err)
	}
}

func TestDockerRuntimeRejectsHostPathAndUnknownFields(t *testing.T) {
	cases := map[string]string{
		"host path": strings.Replace(dockerSample,
			`- "{data}/www:/usr/share/nginx/html"`,
			`- "/etc:/host-etc"`, 1),
		"reserved label": strings.Replace(dockerSample,
			"com.example.role: edge", "saopanel.managed: \"true\"", 1),
		"privileged field": strings.Replace(dockerSample,
			"  restart: unless-stopped", "  privileged: true\n  restart: unless-stopped", 1),
		"bad port": strings.Replace(dockerSample,
			`"8443:443"`, `"70000:443"`, 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/demo.yaml"
			if err := writeFile(path, body); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("%s was accepted", name)
			}
		})
	}
}

func TestDockerRuntimeCannotMixTarballInstall(t *testing.T) {
	body := strings.Replace(dockerSample, "docker:\n",
		"install:\n  type: tarball\n  url: https://example.com/demo-amd64.tar.gz\n"+
			"  sha256: "+strings.Repeat("a", 64)+"\n  size: 1\ndocker:\n", 1)
	if _, err := Load(writeTemp(t, body)); err == nil {
		t.Fatal("runtime docker accepted a tarball install")
	}
}

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	path := t.TempDir() + "/docker.yaml"
	if err := writeFile(path, body); err != nil {
		t.Fatal(err)
	}
	return path
}
