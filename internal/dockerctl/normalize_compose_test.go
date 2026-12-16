package dockerctl

import (
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func TestNormalizeComposeProjectDir(t *testing.T) {
	cases := map[string]string{
		"":                   "",
		"/srv/compose/halo":  "/srv/compose/halo",
		"/srv/compose/halo/": "/srv/compose/halo",
		" /srv/halo ":        "/srv/halo",
	}
	for raw, want := range cases {
		got, err := NormalizeComposeProjectDir(raw)
		if err != nil || got != want {
			t.Fatalf("NormalizeComposeProjectDir(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{
		"srv/halo", "/", "/tmp/../etc", "/var/run/docker.sock",
		"/srv/docker.sock/halo", "/srv/" + strings.Repeat("a", MaxComposeProjectDir),
	} {
		if _, err := NormalizeComposeProjectDir(raw); CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("NormalizeComposeProjectDir(%q) = %v, want invalid", raw, err)
		}
	}
	if got, err := NormalizeComposeProjectDir("/srv/./halo"); err != nil || got != filepath.Clean("/srv/halo") {
		t.Fatalf("clean = %q err=%v", got, err)
	}
}

func TestNormalizeComposeSaveCarriesDirAndPull(t *testing.T) {
	up := false
	req := protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: "halo",
		YAML:       "services:\n  web:\n    image: nginx:alpine\n",
		ProjectDir: "/srv/halo", Pull: true, Up: &up,
	}
	if err := NormalizeManageRequest(&req); err != nil {
		t.Fatal(err)
	}
	if req.Project != "halo" || req.ProjectDir != "/srv/halo" || !req.Pull ||
		req.Up == nil || *req.Up {
		t.Fatalf("normalized = %+v", req)
	}
	bad := protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: "halo",
		YAML: "services: {}\n", ProjectDir: "../escape",
	}
	if err := NormalizeManageRequest(&bad); CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("bad dir = %v", err)
	}
	// project_dir belongs to save only.
	other := protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeApply, Project: "halo", ProjectDir: "/srv/halo",
	}
	if err := NormalizeManageRequest(&other); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("project_dir on apply = %v", err)
	}
	// compose.storage accepts no fields at all.
	storage := protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeStorage, Project: "halo",
	}
	if err := NormalizeManageRequest(&storage); CodeOf(err) != protocol.CodeDockerRequestInvalid {
		t.Fatalf("storage with project = %v", err)
	}
}
