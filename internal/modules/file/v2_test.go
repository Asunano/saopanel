package file

import (
	"archive/zip"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/core/safety/snapshot"
	"saopanel/internal/core/trash"
)

func TestParseModeTable(t *testing.T) {
	cases := []struct {
		in      string
		octal   uint32
		wantErr bool
	}{
		{"755", 0o755, false},
		{"0755", 0o755, false},
		{"0", 0, false},
		{"7777", 0o7777, false},
		{"4755", 0o4755, false},
		{"1777", 0o1777, false},
		{"888", 0, true},
		{"8", 0, true},
		{"17777", 0, true},
		{"-1", 0, true},
		{"0755x", 0, true},
		{"", 0, true},
	}
	for _, tc := range cases {
		_, got, err := parseMode(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("parseMode(%q) did not fail", tc.in)
			}
			continue
		}
		if err != nil || got != tc.octal {
			t.Fatalf("parseMode(%q) = %04o, %v; want %04o", tc.in, got, err, tc.octal)
		}
	}
}

func TestOwnerNameValidation(t *testing.T) {
	for _, ok := range []string{"root", "www-data", "systemd_network", "u1", ""} {
		if err := validateOwnerName("user", ok); err != nil {
			t.Fatalf("validateOwnerName(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"root;rm", "a b", "../etc", "$(id)", "user`id`", "-root"} {
		if err := validateOwnerName("user", bad); err == nil {
			t.Fatalf("validateOwnerName(%q) accepted an unsafe name", bad)
		}
	}
}

func TestChmodToolChangesMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows only models the read-only bit")
	}
	m, dir := fixture(t)
	path := filepath.Join(dir, "perm.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := toolByName(t, m, "file.chmod").Call(context.Background(), mustRaw(t, map[string]string{
		"path": path, "mode": "600",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.(map[string]any)["mode"]; got != "0600" {
		t.Fatalf("mode = %v, want 0600", got)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v err=%v", info.Mode(), err)
	}
}

func TestChmodRefusesReadOnlyGrant(t *testing.T) {
	dir := t.TempDir()
	ro := filepath.Join(dir, "ro")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ro, "a.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pol := policy.New(policy.Options{DataDir: dir, Extra: []policy.Grant{
		{Path: ro, Mode: "ro", Zone: "workspace"},
	}})
	m := New(Deps{Policy: pol, Pipeline: pipelineFor(t, pol), Approvals: allow{}, DataDir: dir})
	if _, err := m.chmod(context.Background(), chmodArgs{Path: path, Mode: "600"}); err == nil {
		t.Fatal("chmod on a read-only grant succeeded")
	}
}

func TestDeleteMovesToTrashAndRestores(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(path, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := toolByName(t, m, "file.delete").Call(context.Background(), mustRaw(t, map[string]string{"path": path}))
	if err != nil {
		t.Fatal(err)
	}
	id, _ := out.(map[string]any)["trash_id"].(string)
	if id == "" {
		t.Fatalf("delete result carries no trash id: %+v", out)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("source still exists after delete: %v", err)
	}
	list, err := toolByName(t, m, "file.trash_list").Call(context.Background(), mustRaw(t, map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	entries := list.(map[string]any)["entries"].([]trash.Entry)
	if len(entries) != 1 || entries[0].ID != id {
		t.Fatalf("trash list = %+v", entries)
	}
	if _, err := toolByName(t, m, "file.trash_restore").Call(context.Background(), mustRaw(t, map[string]string{"id": id})); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "keep me" {
		t.Fatalf("restored content = %q err=%v", got, err)
	}
}

func TestRestoreRefusesExistingTarget(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "conflict.txt")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := m.deleteToTrash(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	id := out.(map[string]any)["trash_id"].(string)
	if err := os.WriteFile(path, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.restoreFromTrash(context.Background(), id); err == nil {
		t.Fatal("restore over an existing target succeeded")
	} else if codeOf(err) != "trash_target_exists" {
		t.Fatalf("restore error code = %q", codeOf(err))
	}
	if got, _ := os.ReadFile(path); string(got) != "new" {
		t.Fatalf("conflict overwrote the target: %q", got)
	}
}

func TestPurgeTrash(t *testing.T) {
	m, dir := fixture(t)
	path := filepath.Join(dir, "purge.txt")
	if err := os.WriteFile(path, []byte("bye"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := m.deleteToTrash(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	id := out.(map[string]any)["trash_id"].(string)
	if _, err := m.purgeTrash(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
	out, err = m.trashList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if entries := out.(map[string]any)["entries"].([]trash.Entry); len(entries) != 0 {
		t.Fatalf("trash not empty after purge: %+v", entries)
	}
}

func TestCompressAndExtractRoundTrip(t *testing.T) {
	m, dir := fixture(t)
	src := filepath.Join(dir, "site")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "index.html"), []byte("<h1>hi</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	destZip := filepath.Join(dir, "site.zip")
	if _, err := m.compress(context.Background(), compressArgs{Paths: []string{src}, Dest: destZip}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "unpacked")
	if _, err := m.extract(context.Background(), extractArgs{Path: destZip, Dest: target}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "site", "index.html"))
	if err != nil || string(got) != "<h1>hi</h1>" {
		t.Fatalf("extracted = %q err=%v", got, err)
	}
}

func TestExtractRejectsZipSlip(t *testing.T) {
	m, dir := fixture(t)
	evil := filepath.Join(dir, "evil.zip")
	f, err := os.Create(evil)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escape.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("pwned")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.extract(context.Background(), extractArgs{Path: evil, Dest: filepath.Join(dir, "out")}); err == nil {
		t.Fatal("zip-slip archive was extracted")
	} else if codeOf(err) != "extract_invalid" {
		t.Fatalf("extract error code = %q", codeOf(err))
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("archive escaped the staging dir: %v", err)
	}
}

func codeOf(err error) string {
	if c, ok := err.(interface{ Code() string }); ok {
		return c.Code()
	}
	return ""
}

func pipelineFor(t *testing.T, pol *policy.Policy) *pipeline.Pipeline {
	t.Helper()
	dir := t.TempDir()
	snaps := snapshot.New(filepath.Join(dir, "snapshots"), snapshot.Options{})
	pipe, err := pipeline.New(pipeline.Options{Policy: pol, Snapshots: snaps,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return pipe
}
