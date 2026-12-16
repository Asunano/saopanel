package dockerbackup

// P12-3 reader tests. The positive case is a round trip through the real
// exporter; the negative cases are hand-built archives that a malicious or
// broken uploader could send.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func readFixture(t *testing.T, archive string, limits Limits) (Bundle, error) {
	t.Helper()
	return ReadBundle(context.Background(), archive,
		filepath.Join(t.TempDir(), "extract"), limits, "")
}

func TestReadBundleRoundTrip(t *testing.T) {
	archive, _ := exportedBundle(t)
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), archive, dest, DefaultLimits(), "")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if bundle.Manifest.Project != "demo" || bundle.Manifest.Source.Arch != "amd64" {
		t.Fatalf("manifest = %+v", bundle.Manifest)
	}
	if bundle.SHA256 == "" || bundle.Bytes == 0 || bundle.Encrypted {
		t.Fatalf("bundle = %+v", bundle)
	}
	body, err := os.ReadFile(filepath.Join(dest, "binds", "data", "hello.txt"))
	if err != nil || string(body) != "hello bind\n" {
		t.Fatalf("bind file = %q err=%v", body, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "images")); err != nil {
		t.Fatalf("image staging: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "compose", ".env")); err != nil {
		t.Fatalf("compose env: %v", err)
	}
}

func TestReadBundleRejectsCorruptHash(t *testing.T) {
	archive, _ := exportedBundle(t)
	broken := mutateEntries(t, archive, func(entries []testEntry) []testEntry {
		idx := findEntry(entries, "manifest.json")
		var manifest protocol.DockerBackupManifest
		if err := json.Unmarshal(entries[idx].Body, &manifest); err != nil {
			t.Fatal(err)
		}
		manifest.Files[0].SHA256 = strings.Repeat("0", 64)
		entries[idx].Body, _ = json.Marshal(manifest)
		return entries
	})
	if _, err := readFixture(t, broken, DefaultLimits()); !isInvalid(err) {
		t.Fatalf("corrupt hash error = %v", err)
	}
}

func TestReadBundleRejectsUnsafeEntries(t *testing.T) {
	archive, _ := exportedBundle(t)
	cases := []struct {
		name  string
		entry testEntry
	}{
		{"traversal", testEntry{Name: "../evil.txt", Body: []byte("x"), Mode: 0o644}},
		{"absolute", testEntry{Name: "/etc/passwd", Body: []byte("x"), Mode: 0o644}},
		{"symlink", testEntry{Name: "binds/data/link", Type: tar.TypeSymlink,
			Link: "/etc/passwd", Mode: 0o777}},
		{"hardlink", testEntry{Name: "binds/data/hard", Type: tar.TypeLink,
			Link: "binds/data/hello.txt", Mode: 0o644}},
		{"device", testEntry{Name: "binds/data/null", Type: tar.TypeChar, Mode: 0o666}},
		{"setuid", testEntry{Name: "binds/data/sudo", Body: []byte("x"), Mode: 0o4755}},
		{"unlisted", testEntry{Name: "extra/payload", Body: []byte("x"), Mode: 0o644}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			broken := mutateEntries(t, archive, func(entries []testEntry) []testEntry {
				return append(entries, tc.entry)
			})
			dest := filepath.Join(t.TempDir(), "extract")
			_, err := ReadBundle(context.Background(), broken, dest, DefaultLimits(), "")
			if !isInvalid(err) {
				t.Fatalf("error = %v, want docker_backup_invalid", err)
			}
			if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("staging directory survived a rejected archive")
			}
		})
	}
}

func TestReadBundleRejectsManifestDrift(t *testing.T) {
	archive, _ := exportedBundle(t)
	cases := map[string]func(*protocol.DockerBackupManifest){
		"format": func(m *protocol.DockerBackupManifest) {
			m.Format = "saopanel-docker-backup/v2"
		},
		"project": func(m *protocol.DockerBackupManifest) {
			m.Project = "../escape"
		},
		"arch": func(m *protocol.DockerBackupManifest) {
			m.Source.Arch = ""
		},
		"compose": func(m *protocol.DockerBackupManifest) {
			m.Files = nil
			m.ComposeSHA256 = ""
		},
		"volume driver": func(m *protocol.DockerBackupManifest) {
			m.Volumes[0].Driver = "nfs"
		},
		"bind archive": func(m *protocol.DockerBackupManifest) {
			m.Binds[0].Archive = "binds/../etc"
		},
		"image archive": func(m *protocol.DockerBackupManifest) {
			m.Images[0].Archive = "images/../../etc/passwd"
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			broken := mutateEntries(t, archive, func(entries []testEntry) []testEntry {
				idx := findEntry(entries, "manifest.json")
				var manifest protocol.DockerBackupManifest
				if err := json.Unmarshal(entries[idx].Body, &manifest); err != nil {
					t.Fatal(err)
				}
				mutate(&manifest)
				entries[idx].Body, _ = json.Marshal(manifest)
				return entries
			})
			if _, err := readFixture(t, broken, DefaultLimits()); !isInvalid(err) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestReadBundleDiskGuard(t *testing.T) {
	archive, _ := exportedBundle(t)
	limits := DefaultLimits()
	limits.FreeSpace = func(string) (int64, error) { return 1, nil }
	limits.ReserveBytes = 0
	if _, err := readFixture(t, archive, limits); !isInvalid(err) {
		t.Fatalf("a full filesystem was accepted: %v", err)
	}
}

// packVolumeTar writes a nested volume tar.gz from raw entries.
func packVolumeTar(t *testing.T, entries []testEntry) string {
	t.Helper()
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		kind := entry.Type
		if kind == 0 {
			kind = tar.TypeReg
		}
		header := &tar.Header{Name: entry.Name, Mode: entry.Mode, Size: int64(len(entry.Body)),
			Typeflag: kind, Format: tar.FormatPAX}
		if kind == tar.TypeDir {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write(entry.Body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "volume.tar.gz")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractVolumeTarRestoresDirMode(t *testing.T) {
	archive := packVolumeTar(t, []testEntry{
		{Name: "open/", Type: tar.TypeDir, Mode: 0o755},
		{Name: "open/file", Body: []byte("x"), Mode: 0o640},
		{Name: "shared/", Type: tar.TypeDir, Mode: 0o775},
		{Name: "shared/ro/", Type: tar.TypeDir, Mode: 0o555},
		{Name: "shared/ro/file", Body: []byte("y"), Mode: 0o444},
	})
	dest := filepath.Join(t.TempDir(), "volume")
	if err := ExtractVolumeTar(context.Background(), archive, dest, DefaultLimits()); err != nil {
		t.Fatalf("ExtractVolumeTar: %v", err)
	}
	for path, want := range map[string]fs.FileMode{
		"open": 0o755, "open/file": 0o640, "shared": 0o775,
		"shared/ro": 0o555, "shared/ro/file": 0o444,
	} {
		info, err := os.Stat(filepath.Join(dest, path))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode = %04o, want %04o", path, info.Mode().Perm(), want)
		}
	}
}

func TestExtractVolumeTarDiskGuardFirstFile(t *testing.T) {
	archive := packVolumeTar(t, []testEntry{
		{Name: "only.bin", Body: bytes.Repeat([]byte("a"), 4096), Mode: 0o644},
	})
	limits := DefaultLimits()
	limits.FreeSpace = func(string) (int64, error) { return 1, nil }
	limits.ReserveBytes = 1
	dest := filepath.Join(t.TempDir(), "volume")
	if err := ExtractVolumeTar(context.Background(), archive, dest, limits); !isInvalid(err) {
		t.Fatalf("a full filesystem was accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "only.bin")); !os.IsNotExist(err) {
		t.Fatal("the first file was written on a full filesystem")
	}
}

func TestReadBundleEncryptedNeedsCrypto(t *testing.T) {
	path := filepath.Join(t.TempDir(), "enc.bin")
	body := append(append([]byte{}, bundleMagic...), make([]byte, 64)...)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := readFixture(t, path, DefaultLimits())
	if err == nil || dockerctl.CodeOf(err) != protocol.CodeDockerBackupEncrypted {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "密码") {
		t.Fatalf("message does not ask for a password: %v", err)
	}
}

func TestExtractVolumeTarRejectsTraversal(t *testing.T) {
	var buffer bytes.Buffer
	gz := gzip.NewWriter(&buffer)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../outside.txt", Mode: 0o644,
		Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = gz.Close()
	path := filepath.Join(t.TempDir(), "volume.tar.gz")
	if err := os.WriteFile(path, buffer.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "volume")
	if err := ExtractVolumeTar(context.Background(), path, dest, DefaultLimits()); err == nil {
		t.Fatal("volume traversal was accepted")
	}
}

func isInvalid(err error) bool {
	return err != nil && dockerctl.CodeOf(err) == protocol.CodeDockerBackupInvalid
}
