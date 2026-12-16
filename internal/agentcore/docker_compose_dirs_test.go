package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/core/store"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// openComposeDirs gives a manager a real node database, so the test exercises
// the migration, the repository and the manager's mapping in one path instead
// of a fake that could disagree with SQL.
func openComposeDirs(t *testing.T, root string) *store.DB {
	t.Helper()
	db, err := store.OpenNode(context.Background(), filepath.Join(root, "state", "node.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestComposeDefaultDirAndNoLegacyRoot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m, calls := newComposeAt(t, root)
	out, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "shop", Body: goodCompose, Start: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantDir := filepath.Join(root, "docker", "compose", "shop")
	if out.ProjectDir != wantDir || out.Path != filepath.Join(wantDir, "compose.yaml") {
		t.Fatalf("save = %+v, want dir %s", out, wantDir)
	}
	if _, err := os.Stat(filepath.Join(wantDir, "compose.yaml")); err != nil {
		t.Fatalf("default file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "compose")); !os.IsNotExist(err) {
		t.Fatalf("legacy <root>/compose was written to: %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("save-only ran the CLI: %v", *calls)
	}
	storage := m.Storage()
	if storage.DockerRoot != filepath.Join(root, "docker") ||
		storage.ComposeRoot != filepath.Join(root, "docker", "compose") ||
		storage.BindsRoot != filepath.Join(root, "docker", "binds") ||
		storage.BackupsRoot != filepath.Join(root, "docker", "backups", "compose") {
		t.Fatalf("storage = %+v", storage)
	}
}

// setupCustomCompose saves one custom project through a manager backed by a
// real node database and returns the pieces the restart tests need.
func setupCustomCompose(t *testing.T, root string) (*store.DB, string) {
	t.Helper()
	ctx := context.Background()
	db := openComposeDirs(t, root)
	custom := filepath.Join(t.TempDir(), "srv", "halo")
	m, calls := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)
	out, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "halo", ProjectDir: custom, Body: goodCompose, Start: true, Pull: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.ProjectDir != custom || out.Path != filepath.Join(custom, "compose.yaml") ||
		!out.Pulled || !out.Started {
		t.Fatalf("custom save = %+v", out)
	}
	if len(*calls) != 2 || !strings.Contains((*calls)[0], "--project-directory "+custom) ||
		!strings.HasSuffix((*calls)[0], " pull") ||
		!strings.HasSuffix((*calls)[1], "up -d --remove-orphans") {
		t.Fatalf("custom argv = %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(custom, "compose.yaml")); err != nil {
		t.Fatalf("custom file missing: %v", err)
	}
	return db, custom
}

func TestComposeCustomDirPersistsAcrossRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, custom := setupCustomCompose(t, root)

	// A new manager in the same process is the restart stand-in: it has no
	// in-memory knowledge, only the node database.
	m2, _ := newComposeAt(t, root)
	m2.dirs = newComposeProjectDirs(db)
	file, err := m2.File(ctx, "halo")
	if err != nil || file.Content != goodCompose || file.Path != filepath.Join(custom, "compose.yaml") {
		t.Fatalf("file after restart = %+v err=%v", file, err)
	}
	list, err := m2.Projects(ctx)
	if err != nil || list.Count != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	p := list.Projects[0]
	if p.Name != "halo" || p.WorkingDir != custom || p.StorageSource != sourceDirCustom ||
		p.DefaultDir != filepath.Join(root, "docker", "compose", "halo") {
		t.Fatalf("custom list row = %+v", p)
	}
}

func TestComposeCustomDirActionsAfterRestart(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, custom := setupCustomCompose(t, root)
	m2, calls := newComposeAt(t, root)
	m2.dirs = newComposeProjectDirs(db)

	applied, err := m2.Apply(ctx, "halo")
	if err != nil || applied.ProjectDir != custom {
		t.Fatalf("apply = %+v err=%v", applied, err)
	}
	if len(*calls) != 1 || !strings.Contains((*calls)[0], "--project-directory "+custom) {
		t.Fatalf("apply argv = %v", *calls)
	}
	if logs, err := m2.Logs(ctx, "halo", 10); err != nil || logs.Project != "halo" {
		t.Fatalf("logs = %+v err=%v", logs, err)
	}
	backup, err := m2.Backup(ctx, "halo")
	if err != nil || !strings.Contains(backup.Path, filepath.Join(root, "docker", "backups", "compose", "halo")) {
		t.Fatalf("backup = %+v err=%v", backup, err)
	}
	removed, err := m2.Remove(ctx, "halo", "halo", false)
	if err != nil || !removed.Removed {
		t.Fatalf("remove = %+v err=%v", removed, err)
	}
	if _, err := os.Stat(custom); !os.IsNotExist(err) {
		t.Fatalf("custom dir survived remove: %v", err)
	}
	if _, found, err := m2.lookup(ctx, "halo"); err != nil || found {
		t.Fatalf("mapping survived remove: found=%v err=%v", found, err)
	}
}

func TestComposeCustomDirValidation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	// A first project owns its directory; a second may not nest in it.
	first := filepath.Join(t.TempDir(), "srv", "first")
	if _, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "first", ProjectDir: first, Body: goodCompose, Start: false,
	}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"relative":      "srv/halo",
		"root":          "/",
		"dotdot":        "/tmp/../escape",
		"socket":        "/var/run/docker.sock",
		"docker root":   filepath.Join(root, "docker"),
		"data root":     filepath.Join(root, "docker", "data", "halo"),
		"other project": filepath.Join(first, "nested"),
		"other exact":   first,
		"proc":          "/proc/halo",
	}
	for name, dir := range cases {
		_, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "second", ProjectDir: dir, Body: goodCompose, Start: false,
		})
		if dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("%s dir %q accepted: %v", name, dir, err)
		}
	}

	// A directory the panel never wrote may not already hold a compose file.
	occupied := filepath.Join(t.TempDir(), "occupied")
	if err := os.MkdirAll(occupied, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupied, "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "second", ProjectDir: occupied, Body: goodCompose, Start: false,
	}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("occupied dir accepted: %v", err)
	}
}

func TestComposeCustomDirNeedsDatabase(t *testing.T) {
	m, _ := newTestCompose(t)
	if _, err := m.SaveProject(context.Background(), composeSaveOptions{
		Project: "halo", ProjectDir: filepath.Join(t.TempDir(), "halo"), Body: goodCompose,
	}); err == nil {
		t.Fatal("custom directory accepted without a persistent store")
	}
}

func TestComposePullOnlyWhenStarting(t *testing.T) {
	ctx := context.Background()
	m, calls := newActionCompose(t, "pull")
	out, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "shop", Body: goodCompose, Start: true, Pull: true,
	})
	if err == nil || !strings.Contains(err.Error(), "pull") {
		t.Fatalf("pull failure = %v", err)
	}
	if out.Started || out.Pulled {
		t.Fatalf("pull failure reported started/pulled: %+v", out)
	}
	if len(*calls) != 1 || !strings.HasSuffix((*calls)[0], " pull") {
		t.Fatalf("up ran after failed pull: %v", *calls)
	}
	out, err = m.SaveProject(ctx, composeSaveOptions{
		Project: "shop", Body: goodCompose, Start: false, Pull: true,
	})
	if err != nil || out.Started || out.Pulled {
		t.Fatalf("save-only = %+v err=%v", out, err)
	}
	if len(*calls) != 1 {
		t.Fatalf("save-only pulled: %v", *calls)
	}
}
