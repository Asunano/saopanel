package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSafeRelative(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"plain", "a/b.txt", "a/b.txt", false},
		{"backslash", `a\b.txt`, "a/b.txt", false},
		{"nul", "a\x00b", "", true},
		{"empty", "", "", true},
		{"absolute", "/etc/passwd", "", true},
		{"drive", `C:/windows`, "", true},
		{"dotdot", "../evil", "", true},
		{"nested_dotdot", "a/../../evil", "", true},
		{"dot_prefix", "./a", "a", false},
		{"dot_root", "./", "", false},
		{"dot_root_plain", ".", "", false},
		{"inner_dot", "a/./b", "", true},
		{"dot_traversal", "./../evil", "", true},
		{"double_slash", "a//b", "", true},
		{"trailing_slash", "a/", "a", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SafeRelative(tc.in)
			if tc.wantErr {
				if !errors.Is(err, ErrUnsafeEntry) {
					t.Fatalf("SafeRelative(%q) err = %v, want ErrUnsafeEntry", tc.in, err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("SafeRelative(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractZipRejectsSlip(t *testing.T) {
	dir := t.TempDir()
	staging := filepath.Join(dir, "out")
	raw := zipBytes(t, map[string]string{"../evil.txt": "pwned"})
	_, err := Extract(context.Background(), bytes.NewReader(raw), int64(len(raw)), FormatZip, staging)
	if !errors.Is(err, ErrUnsafeEntry) {
		t.Fatalf("Extract err = %v, want ErrUnsafeEntry", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("escape file exists outside staging: %v", err)
	}
}

func TestExtractZipRejectsSymlink(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: "link"}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("../outside")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	_, err = Extract(context.Background(), bytes.NewReader(raw), int64(len(raw)), FormatZip, t.TempDir())
	if !errors.Is(err, ErrUnsafeEntry) {
		t.Fatalf("Extract symlink err = %v, want ErrUnsafeEntry", err)
	}
}

func TestExtractTarRejectsSlip(t *testing.T) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	if err := tw.WriteHeader(&tar.Header{Name: "../evil.txt", Mode: 0o644, Size: 5, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("pwned")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	raw := buf.Bytes()
	_, err := Extract(context.Background(), bytes.NewReader(raw), int64(len(raw)), FormatTarGz, filepath.Join(dir, "out"))
	if !errors.Is(err, ErrUnsafeEntry) {
		t.Fatalf("Extract err = %v, want ErrUnsafeEntry", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("escape file exists outside staging: %v", err)
	}
}

func roundTrip(t *testing.T, format Format, outName string) {
	t.Helper()
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "hello.txt"), []byte("hello archive"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "nested.txt"), []byte("nested"), 0o600); err != nil {
		t.Fatal(err)
	}
	archiveFile := filepath.Join(t.TempDir(), outName)
	f, err := os.Create(archiveFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compress(context.Background(), f, format, []Source{{Path: src, Name: "tree"}}); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	rf, err := os.Open(archiveFile)
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Close()
	info, err := rf.Stat()
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "unpacked")
	if _, err := Extract(context.Background(), rf, info.Size(), format, dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "tree", "sub", "nested.txt"))
	if err != nil || string(got) != "nested" {
		t.Fatalf("nested = %q err=%v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(dest, "tree", "hello.txt"))
	if err != nil || string(got) != "hello archive" {
		t.Fatalf("hello = %q err=%v", got, err)
	}
}

func TestRoundTripZip(t *testing.T) { roundTrip(t, FormatZip, "tree.zip") }

func TestRoundTripTarGz(t *testing.T) { roundTrip(t, FormatTarGz, "tree.tar.gz") }

func TestDetect(t *testing.T) {
	for name, want := range map[string]Format{
		"a.zip":     FormatZip,
		"a.tar.gz":  FormatTarGz,
		"a.tgz":     FormatTarGz,
		"a.txt":     "",
		"a.tar.bz2": "",
	} {
		got, err := Detect(name)
		if want == "" {
			if err == nil {
				t.Fatalf("Detect(%q) = %q, want error", name, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Fatalf("Detect(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
}

// tar czf ctx.tar.gz -C dir . writes "./" and "./Dockerfile"; that is the shape
// the image build context has, so extraction must accept it.
func TestExtractTarGzWithDotPrefix(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755})
	body := []byte("FROM alpine\n")
	_ = tw.WriteHeader(&tar.Header{Name: "./Dockerfile", Mode: 0o600, Size: int64(len(body))})
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gz.Close()

	raw := buf.Bytes()
	dest := t.TempDir()
	if _, err := Extract(context.Background(), bytes.NewReader(raw), int64(len(raw)), FormatTarGz, dest); err != nil {
		t.Fatalf("extract: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "Dockerfile"))
	if err != nil || string(got) != "FROM alpine\n" {
		t.Fatalf("Dockerfile = %q err=%v", got, err)
	}
}
