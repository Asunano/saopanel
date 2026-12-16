package agentcore

// P11 F1/F6: the Compose project directory host policy and the non-recursive
// removal. These tests are the specification of what a node is willing to own:
// protected system trees, the panel tree, other projects, symlinks and
// non-empty directories are refused, and removal deletes only panel files.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// TestComposeCustomDirRefusesProtectedSystemRoots covers the deny list. The
// check is lexical and runs before any filesystem access, so the test never
// touches the host trees it names.
func TestComposeCustomDirRefusesProtectedSystemRoots(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	m, calls := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	dirs := []string{
		"/etc", "/etc/docker", "/etc/docker/daemon.json", "/etc/systemd/system",
		"/usr", "/usr/local/share/app", "/bin", "/sbin",
		"/lib", "/lib32", "/lib64", "/libx32",
		"/boot", "/boot/grub", "/dev", "/dev/shm", "/proc", "/proc/1",
		"/sys", "/sys/class", "/run", "/var/run",
		"/root", "/root/.ssh", "/var/lib", "/var/lib/docker", "/var/lib/docker/volumes",
	}
	for _, dir := range dirs {
		_, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "halo", ProjectDir: dir, Body: goodCompose,
		})
		if dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("protected dir %q accepted: %v", dir, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused directory reached the CLI: %v", *calls)
	}
}

// TestComposeCustomDirRefusesPanelRoot covers both directions of the panel
// tree: inside it (below a slot or below an arbitrary name) and above it.
func TestComposeCustomDirRefusesPanelRoot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	dirs := []string{
		root,
		filepath.Join(root, "random"),
		filepath.Join(root, "docker", "custom"),
		filepath.Join(root, "www", "app"),
		filepath.Dir(root), // an ancestor of the panel tree
	}
	for _, dir := range dirs {
		if _, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "halo", ProjectDir: dir, Body: goodCompose,
		}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("panel tree dir %q accepted: %v", dir, err)
		}
	}
}

// TestComposeCustomDirMustBeEmpty refuses to adopt a directory that already
// holds files: compose.yaml could be another project's, and anything else is
// user data the panel must not write next to.
func TestComposeCustomDirMustBeEmpty(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	base := t.TempDir()
	for name, file := range map[string]string{
		"user file":    "notes.txt",
		"compose file": composeFileName,
		"subdirectory": "data",
	} {
		dir := filepath.Join(base, strings.ReplaceAll(name, " ", "-"))
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(file)), 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, file)
		if file == "subdirectory" {
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "halo", ProjectDir: dir, Body: goodCompose,
		}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("%s: non-empty dir accepted: %v", name, err)
		}
	}

	// An existing empty directory is adoptable; a missing one is created under
	// a safe parent.
	empty := filepath.Join(base, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveProject(ctx, composeSaveOptions{
		Project: "halo", ProjectDir: empty, Body: goodCompose,
	}); err != nil {
		t.Fatalf("empty dir refused: %v", err)
	}
}

// TestComposeCustomDirRefusesSymlinkEscape refuses a symlinked directory and a
// symlinked ancestor, because the resolved tree would differ from the path the
// operator named and from the path a later delete would use.
func TestComposeCustomDirRefusesSymlinkEscape(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	viaParent := filepath.Join(link, "child")
	// A file in the ancestor chain is not a creatable parent either.
	notDir := filepath.Join(base, "a-file")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	underFile := filepath.Join(notDir, "child")

	for name, dir := range map[string]string{
		"symlink itself":   link,
		"symlink ancestor": viaParent,
		"ancestor not dir": underFile,
	} {
		if _, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "halo", ProjectDir: dir, Body: goodCompose,
		}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("%s dir %q accepted: %v", name, dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(real, "child")); !os.IsNotExist(err) {
		t.Fatalf("a refused symlink escape created %s: %v", filepath.Join(real, "child"), err)
	}
}

// TestComposeRemoveDeletesOnlyPanelFiles proves the happy path: compose.yaml,
// .env and the .env rotation copy are panel files, so the directory becomes
// empty and is rmdir'd.
func TestComposeRemoveDeletesOnlyPanelFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db := openComposeDirs(t, root)
	custom := filepath.Join(t.TempDir(), "srv", "app")
	m, _ := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	for _, env := range []string{"A=1\n", "A=2\n"} {
		if _, err := m.SaveProject(ctx, composeSaveOptions{
			Project: "app", ProjectDir: custom, Body: goodCompose, Env: env,
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{composeFileName, ".env", ".env.bak"} {
		if _, err := os.Stat(filepath.Join(custom, name)); err != nil {
			t.Fatalf("%s missing before remove: %v", name, err)
		}
	}
	out, err := m.Remove(ctx, "app", "app", false)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Removed || out.DirPreserved || out.DirPreservedEntries != 0 {
		t.Fatalf("remove = %+v", out)
	}
	if _, err := os.Stat(custom); !os.IsNotExist(err) {
		t.Fatalf("custom dir survived remove: %v", err)
	}
}

// TestComposeRemovePreservesUserFiles is F6: a file the operator added after
// the save keeps the directory in place, while the panel files still go.
func TestComposeRemovePreservesUserFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	db, custom := setupCustomCompose(t, root)
	userFile := filepath.Join(custom, "notes.txt")
	if err := os.WriteFile(userFile, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, calls := newComposeAt(t, root)
	m.dirs = newComposeProjectDirs(db)

	out, err := m.Remove(ctx, "halo", "halo", false)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Removed || !out.DirPreserved || out.DirPreservedEntries != 1 {
		t.Fatalf("remove = %+v", out)
	}
	if !strings.Contains(out.Output, custom) || !strings.Contains(out.Output, "已保留") {
		t.Fatalf("remove output does not explain the kept directory: %q", out.Output)
	}
	if raw, err := os.ReadFile(userFile); err != nil || string(raw) != "mine" {
		t.Fatalf("user file = %q err=%v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(custom, composeFileName)); !os.IsNotExist(err) {
		t.Fatalf("panel compose file survived remove: %v", err)
	}
	if _, err := os.Stat(custom); err != nil {
		t.Fatalf("custom dir must stay when it is non-empty: %v", err)
	}
	if _, found, err := m.lookup(ctx, "halo"); err != nil || found {
		t.Fatalf("mapping survived remove: found=%v err=%v", found, err)
	}
	if !strings.HasSuffix((*calls)[0], "down --remove-orphans") {
		t.Fatalf("down argv = %v", *calls)
	}
}

// TestComposeSaveRefusesTamperedCustomDir applies the same guard to the write
// path: a stored mapping that now names /etc, the panel tree or a symlink must
// not receive compose.yaml on a re-save that carries no project_dir.
func TestComposeSaveRefusesTamperedCustomDir(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	db := openComposeDirs(t, m.layout.Root())
	m.dirs = newComposeProjectDirs(db)

	real := filepath.Join(t.TempDir(), "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	for project, dir := range map[string]string{
		"evil":  "/etc",
		"panel": filepath.Join(m.layout.Root(), "www", "site"),
		"linky": link,
	} {
		if err := m.dirs.Upsert(ctx, composeProjectRecord{
			Project: project, Dir: dir, Source: sourceDirCustom,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := m.SaveProject(ctx, composeSaveOptions{
			Project: project, Body: goodCompose,
		}); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
			t.Fatalf("stored dir %q accepted on re-save: %v", dir, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("a refused stored directory reached the CLI: %v", *calls)
	}
	if _, err := os.Stat(filepath.Join(real, composeFileName)); !os.IsNotExist(err) {
		t.Fatalf("a re-save wrote through the symlink: %v", err)
	}
}

// TestComposeRemoveRefusesTamperedCustomDir re-checks a persisted mapping at
// removal time: a corrupted row must never turn a delete into /etc or through a
// symlink created after the save.
func TestComposeRemoveRefusesTamperedCustomDir(t *testing.T) {
	ctx := context.Background()
	m, calls := newTestCompose(t)
	db := openComposeDirs(t, m.layout.Root())
	m.dirs = newComposeProjectDirs(db)
	if err := m.dirs.Upsert(ctx, composeProjectRecord{
		Project: "evil", Dir: "/etc", Source: sourceDirCustom,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Remove(ctx, "evil", "evil", false); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("tampered mapping removal = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("a tampered mapping reached the CLI: %v", *calls)
	}

	// A directory replaced by a symlink after the save is refused too.
	db2, custom := setupCustomCompose(t, m.layout.Root())
	real := custom + "-real"
	if err := os.Rename(custom, real); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, custom); err != nil {
		t.Fatal(err)
	}
	m2, calls2 := newComposeAt(t, m.layout.Root())
	m2.dirs = newComposeProjectDirs(db2)
	if _, err := m2.Remove(ctx, "halo", "halo", false); dockerctl.CodeOf(err) != protocol.CodeDockerComposeInvalid {
		t.Fatalf("symlinked project dir removal = %v", err)
	}
	if len(*calls2) != 0 {
		t.Fatalf("a symlinked project dir reached the CLI: %v", *calls2)
	}
	if _, err := os.Stat(filepath.Join(real, composeFileName)); err != nil {
		t.Fatalf("the symlink target lost the compose file: %v", err)
	}
}

// TestComposeRemoveDefaultDirIsNotRecursive applies the same rule to the
// default project directory: an unexpected file keeps it, an ordinary project
// still disappears.
func TestComposeRemoveDefaultDirIsNotRecursive(t *testing.T) {
	ctx := context.Background()
	m, _ := newTestCompose(t)
	if _, err := m.Save(ctx, "shop", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(m.root, "shop")
	if err := os.WriteFile(filepath.Join(dir, "extra.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := m.Remove(ctx, "shop", "shop", false)
	if err != nil || !out.Removed || !out.DirPreserved {
		t.Fatalf("remove with extra file = %+v err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "extra.txt")); err != nil {
		t.Fatalf("extra file deleted: %v", err)
	}

	m2, _ := newTestCompose(t)
	if _, err := m2.Save(ctx, "plain", goodCompose, false); err != nil {
		t.Fatal(err)
	}
	out, err = m2.Remove(ctx, "plain", "plain", false)
	if err != nil || !out.Removed || out.DirPreserved {
		t.Fatalf("clean default remove = %+v err=%v", out, err)
	}
	if _, err := os.Stat(filepath.Join(m2.root, "plain")); !os.IsNotExist(err) {
		t.Fatalf("default dir survived remove: %v", err)
	}
}
