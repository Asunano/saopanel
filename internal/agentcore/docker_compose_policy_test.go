package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// TestComposeSaveOnlyDoesNotStart is audit D10: "仅保存" must write the file and
// leave the daemon alone; only apply/up runs `up -d`.
func TestComposeSaveOnlyDoesNotStart(t *testing.T) {
	m, calls := newTestCompose(t)
	out, err := m.Save(context.Background(), "shop", goodCompose, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Started || len(*calls) != 0 {
		t.Fatalf("save-only started=%v calls=%v", out.Started, *calls)
	}
	if _, err := os.Stat(filepath.Join(m.root, "shop", "compose.yaml")); err != nil {
		t.Fatalf("file missing: %v", err)
	}
	started, err := m.Save(context.Background(), "shop", goodCompose, true)
	if err != nil || !started.Started || len(*calls) != 1 {
		t.Fatalf("save+start = %+v err=%v calls=%v", started, err, *calls)
	}
}

// TestComposeSaveHonoursUpFlag checks the protocol flag reaches the manager: a
// nil flag is the historical save-and-start, false is save-only.
func TestComposeSaveHonoursUpFlag(t *testing.T) {
	m, calls := newTestCompose(t)
	d := &agentDocker{compose: m}
	noUp := false
	if _, err := d.composeDo(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: "shop",
		YAML: goodCompose, Up: &noUp,
	}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 0 {
		t.Fatalf("up=false reached the CLI: %v", *calls)
	}
	if _, err := d.composeDo(context.Background(), protocol.DockerManageRequest{
		Action: protocol.DockerActionComposeSave, Project: "shop", YAML: goodCompose,
	}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], "up -d --remove-orphans") {
		t.Fatalf("nil up flag calls = %v, want the historical save-and-start", *calls)
	}
}

// TestComposeBindInsideRootsHasNoWarning keeps the quiet half of the bind
// policy: a bind under www is a panel-owned volume and deserves no warning.
// Dangerous binds are covered by docker_compose_risk_test.go.
func TestComposeBindInsideRootsHasNoWarning(t *testing.T) {
	base := t.TempDir()
	allowed := filepath.Join(base, "www")
	if err := os.MkdirAll(allowed, 0o755); err != nil {
		t.Fatal(err)
	}
	m, calls := newTestCompose(t)
	m.bindRoots = []string{allowed}

	allowedBody := "services:\n  web:\n    image: nginx:alpine\n    volumes:\n      - " +
		allowed + ":/data:ro\n"
	out, err := m.Save(context.Background(), "ok", allowedBody, false)
	if err != nil {
		t.Fatalf("a bind inside www must be accepted: %v", err)
	}
	if len(out.Warnings) != 0 {
		t.Fatalf("an in-root bind warned: %v", out.Warnings)
	}
	if len(*calls) != 0 {
		t.Fatalf("save-only reached the CLI: %v", *calls)
	}
}

// TestComposePolicyAllowsProjectRelativeBuild keeps the useful case working: a
// build context beside the compose file is inside the panel-owned project dir.
func TestComposePolicyAllowsProjectRelativeBuild(t *testing.T) {
	m, _ := newTestCompose(t)
	body := "services:\n  web:\n    build:\n      context: .\n      dockerfile: Dockerfile\n"
	out, err := m.Save(context.Background(), "app", body, false)
	if err != nil {
		t.Fatalf("project-relative build: %v", err)
	}
	if len(out.Warnings) != 0 {
		t.Fatalf("a project-relative build warned: %v", out.Warnings)
	}
}
