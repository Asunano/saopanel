package dockerbackup

// Bundles that used to be refused by the importer: a bind of the project root
// packs compose.yaml twice, and a .env (or an empty override file) that is not
// a compose document must not be parsed for ports.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

// importProject exports a project whose files are replaced by the given ones
// and reads the archive back into a validated bundle.
func importProject(t *testing.T, files map[string]string) (Bundle, *fakeDocker) {
	t.Helper()
	root, projectDir, docker := newExportFixture(t)
	for name, body := range files {
		mustWrite(t, filepath.Join(projectDir, name), body)
	}
	exporter := newTestExporter(root, docker)
	result, err := exporter.Export(context.Background(), "demo", projectDir, ExportOptions{})
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	bundle, err := ReadBundle(context.Background(), result.Archive,
		filepath.Join(t.TempDir(), "extract"), DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	return bundle, docker
}

// restoreImported runs one restore against a fresh daemon and answers the
// project directory it used.
func restoreImported(t *testing.T, bundle Bundle, source *fakeDocker,
	opt RestoreOptions) (protocol.DockerBackupRestoreResult, string, error) {
	t.Helper()
	fake := newFakeRestoreDocker(t)
	for ref, image := range source.images {
		fake.loadTags[ref] = image
	}
	root := filepath.Join(t.TempDir(), "compose")
	restorer := &Restorer{Docker: fake, ProjectRoot: root, Arch: "amd64",
		Limits: DefaultLimits()}
	result, err := restorer.Restore(context.Background(), bundle, opt)
	return result, filepath.Join(root, "demo"), err
}

func TestRestoreRootBindReplacesPackedComposeFiles(t *testing.T) {
	bundle, source := importProject(t, map[string]string{
		"compose.yaml": "services:\n  web:\n    image: busybox:1.36\n" +
			"    ports:\n      - \"8090:80\"\n    volumes:\n      - .:/app\n",
	})
	_, dir, err := restoreImported(t, bundle, source, RestoreOptions{
		PortOverrides: []protocol.DockerBackupPortOverride{
			{Service: "web", Old: "8090", New: "18090"},
		},
	})
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, name := range []string{composeMainFile, dotEnvFile} {
		info, statErr := os.Stat(filepath.Join(dir, name))
		if statErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode=%v err=%v", name, info.Mode().Perm(), statErr)
		}
	}
	body, err := os.ReadFile(filepath.Join(dir, composeMainFile))
	if err != nil || !strings.Contains(string(body), `"18090:80"`) {
		t.Fatalf("compose.yaml = %s err=%v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data", "hello.txt")); err != nil {
		t.Fatalf("root bind data: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".compose-") {
			t.Fatalf("temporary file survived: %s", entry.Name())
		}
	}
}

func TestRestoreAllowsSideFilesThatAreNotCompose(t *testing.T) {
	cases := map[string]struct{ file, body string }{
		"empty-env":        {dotEnvFile, ""},
		"comment-only-env": {dotEnvFile, "# production overrides\n\n"},
		"tab-indent-env":   {dotEnvFile, "\tFOO=bar\n"},
		"empty-override":   {"compose.override.yaml", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			bundle, source := importProject(t, map[string]string{tc.file: tc.body})
			_, dir, err := restoreImported(t, bundle, source, RestoreOptions{})
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			restored, readErr := os.ReadFile(filepath.Join(dir, tc.file))
			if readErr != nil || string(restored) != tc.body {
				t.Fatalf("%s = %q err=%v", tc.file, restored, readErr)
			}
		})
	}
}

func TestRestoreStillRefusesEmptyMainCompose(t *testing.T) {
	if _, err := parseComposePorts([]byte("# nothing here\n"), composeMainFile); !isInvalid(err) {
		t.Fatalf("an empty compose.yaml was accepted: %v", err)
	}
}
