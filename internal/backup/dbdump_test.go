package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCreateArchiveCarriesDatabaseDumps(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "www", "blog")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("blog"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := writeDumpFixture(t, dir, "first.sql", "CREATE TABLE a (id int);\n")
	second := writeDumpFixture(t, dir, "second.sql", "CREATE TABLE b (id int);\n")
	archive := filepath.Join(dir, "backups", "blog", "b1.tar.gz")
	res, err := CreateArchive(context.Background(), CreateRequest{
		BackupID: "b1", SiteID: "blog", SiteName: "Blog",
		Domains: []string{"blog.test"}, Runtime: "static", Template: "static",
		SiteJSON: `{"id":"blog"}`, Conf: "server { listen 80; }\n",
		Root: root, Archive: archive, Node: "local", Actor: "admin",
		Tool: "site.backup",
		Databases: []DatabaseSource{
			dumpSource("mariadb", "app", first),
			dumpSource("postgres", "shop", second),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Manifest.DBIncluded || len(res.Manifest.Databases) != 2 {
		t.Fatalf("manifest = %+v", res.Manifest)
	}
	if res.Manifest.Databases[0].Entry != "databases/0001.sql" ||
		res.Manifest.Databases[1].Entry != "databases/0002.sql" {
		t.Fatalf("entries = %+v", res.Manifest.Databases)
	}
	side, err := ReadSidecar(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(side.Databases) != 2 || side.DatabaseBytes == 0 {
		t.Fatalf("sidecar = %+v", side)
	}
	manifest, err := ReadArchiveManifest(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Databases) != 2 || manifest.Databases[0].SHA256 == "" {
		t.Fatalf("archive manifest = %+v", manifest)
	}
	staged, err := StageArchive(context.Background(), StageRequest{
		Archive: archive, Dir: filepath.Join(dir, "stage"), ExpectedSiteID: "blog",
	})
	if err != nil {
		t.Fatal(err)
	}
	assertStagedDumps(t, staged)
}

func assertStagedDumps(t *testing.T, staged Staged) {
	t.Helper()
	if len(staged.Databases) != 2 {
		t.Fatalf("staged databases = %+v", staged.Databases)
	}
	for i, dump := range staged.Databases {
		got, err := os.ReadFile(dump.Path)
		if err != nil {
			t.Fatal(err)
		}
		want := "CREATE TABLE a (id int);\n"
		if i == 1 {
			want = "CREATE TABLE b (id int);\n"
		}
		if string(got) != want {
			t.Fatalf("dump %d = %q, want %q", i, got, want)
		}
	}
}

func TestDatabaseDumpRejectsUnsafeEntryAndDigest(t *testing.T) {
	base := DatabaseDump{
		ServerID: "mariadb", Database: "app", Engine: "mysql",
		Entry: "databases/0001.sql", SizeBytes: 10,
		SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid dump rejected: %v", err)
	}
	unsafe := base
	unsafe.Entry = "databases/../escape.sql"
	if err := unsafe.Validate(); err == nil {
		t.Fatal("traversal entry accepted")
	}
	badDigest := base
	badDigest.SHA256 = "not-a-digest"
	if err := badDigest.Validate(); err == nil {
		t.Fatal("bad digest accepted")
	}
}

func TestStagingDatabasePathRejectsEscape(t *testing.T) {
	if _, err := StagingDatabasePath(t.TempDir(), "../escape.sql"); err == nil {
		t.Fatal("escape accepted")
	}
}

func writeDumpFixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func dumpSource(server, database, path string) DatabaseSource {
	raw, _ := os.ReadFile(path)
	sum := sha256.Sum256(raw)
	return DatabaseSource{
		ServerID: server, Database: database, Engine: "mysql",
		Tool: "mariadb-dump", SourcePath: path, SizeBytes: int64(len(raw)),
		SHA256: hex.EncodeToString(sum[:]), CreatedAt: time.Now().UTC(),
	}
}
