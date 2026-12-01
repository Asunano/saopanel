package config

import "testing"

func TestDockerDefaultsOff(t *testing.T) {
	cfg, err := Load(writeTemp(t, "data_dir: /srv/saopanel\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DockerEnabled() {
		t.Fatal("docker must default to disabled")
	}
	if got := cfg.DockerSocket(); got != "/var/run/docker.sock" {
		t.Fatalf("socket = %q", got)
	}
}

func TestDockerConfigAndEnv(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
docker:
  enabled: false
  socket: /run/docker.sock
  allowed_containers:
    - " web-* "
    - ""
    - "db"
  allow_all_containers: false
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DockerEnabled() || cfg.DockerSocket() != "/run/docker.sock" ||
		len(cfg.Docker.AllowedContainers) != 2 ||
		cfg.Docker.AllowedContainers[0] != "web-*" {
		t.Fatalf("docker = %+v", cfg.Docker)
	}
	t.Setenv("SAOPANEL_DOCKER_ENABLED", "on")
	t.Setenv("SAOPANEL_DOCKER_SOCKET", "/run/docker-alt.sock")
	t.Setenv("SAOPANEL_DOCKER_ALLOW_ALL", "1")
	cfg, err = Load(writeTemp(t, "docker:\n  enabled: false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.DockerEnabled() || !cfg.Docker.AllowAllContainers ||
		cfg.DockerSocket() != "/run/docker-alt.sock" {
		t.Fatalf("env did not win: %+v socket=%q", cfg.Docker, cfg.DockerSocket())
	}
}

func TestDockerSocketMustBeAbsolute(t *testing.T) {
	if _, err := Load(writeTemp(t, "docker:\n  socket: docker.sock\n")); err == nil {
		t.Fatal("relative docker.socket must fail startup")
	}
}
