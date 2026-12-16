package agentcore

import (
	"path/filepath"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/internal/paths"
	"saopanel/pkg/protocol"
)

func TestCreateBindRootDefaultsUnderInstallationRoot(t *testing.T) {
	root := t.TempDir()
	paths.SetRoot(root)
	t.Cleanup(func() { paths.SetRoot("") })
	got, err := createBindRoot(protocol.DockerCreateSpec{Image: "alpine:3.20", Name: "web-1"})
	if err != nil {
		t.Fatalf("default bind root: %v", err)
	}
	want := filepath.Join(root, "docker", "binds", "web-1")
	if got != want {
		t.Fatalf("bind root = %q, want %q", got, want)
	}
}

func TestCreateBindRootPreservesExplicitRoot(t *testing.T) {
	paths.SetRoot(t.TempDir())
	t.Cleanup(func() { paths.SetRoot("") })
	got, err := createBindRoot(protocol.DockerCreateSpec{
		Image: "alpine:3.20", Name: "web-1", BindRoot: "/srv/binds/web-1",
	})
	if err != nil || got != "/srv/binds/web-1" {
		t.Fatalf("explicit bind root = %q err=%v", got, err)
	}
}

// The default is keyed by the name the normalizer resolved, including the
// generated name a blank form produces.
func TestCreateBindRootUsesResolvedGeneratedName(t *testing.T) {
	paths.SetRoot(t.TempDir())
	t.Cleanup(func() { paths.SetRoot("") })
	spec := protocol.DockerCreateSpec{Image: "alpine:3.20"}
	if err := dockerctl.NormalizeCreateSpec(&spec); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	got, err := createBindRoot(spec)
	if err != nil {
		t.Fatalf("bind root: %v", err)
	}
	if filepath.Base(got) != spec.Name {
		t.Fatalf("bind root %q is not keyed by %q", got, spec.Name)
	}
}
