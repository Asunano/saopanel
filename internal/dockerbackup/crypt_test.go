package dockerbackup

// Encrypted bundle round trips: the container format has a tested producer and
// consumer, and the reader accepts the same encrypted bytes end to end.

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"testing"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func encryptBytes(t *testing.T, plain []byte, password string, chunk int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := EncryptArchive(bytes.NewReader(plain), &out, password, chunk); err != nil {
		t.Fatalf("EncryptArchive: %v", err)
	}
	return out.Bytes()
}

func decryptAll(t *testing.T, sealed []byte, password string) ([]byte, error) {
	t.Helper()
	reader, err := openEncryptedStream(bytes.NewReader(sealed), password)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(reader)
}

func TestEncryptRoundTrip(t *testing.T) {
	chunk := 4096
	for _, size := range []int{1, chunk - 1, chunk, 3*chunk + 17} {
		plain := make([]byte, size)
		if _, err := rand.Read(plain); err != nil {
			t.Fatal(err)
		}
		sealed := encryptBytes(t, plain, "correct horse", chunk)
		got, err := decryptAll(t, sealed, "correct horse")
		if err != nil {
			t.Fatalf("size %d: %v", size, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("size %d: plaintext mismatch", size)
		}
	}
}

func TestEncryptWrongPassword(t *testing.T) {
	sealed := encryptBytes(t, []byte("hello"), "right", 4096)
	if _, err := decryptAll(t, sealed, "wrong"); dockerctl.CodeOf(err) !=
		protocol.CodeDockerBackupEncrypted {
		t.Fatalf("error = %v", err)
	}
	if _, err := decryptAll(t, sealed, ""); dockerctl.CodeOf(err) !=
		protocol.CodeDockerBackupEncrypted {
		t.Fatalf("empty password error = %v", err)
	}
}

func TestEncryptTruncated(t *testing.T) {
	plain := bytes.Repeat([]byte("a"), 5000)
	sealed := encryptBytes(t, plain, "pw", 4096)
	for _, cut := range []int{encHeaderLen, len(sealed) - 5} {
		if _, err := decryptAll(t, sealed[:cut], "pw"); err == nil {
			t.Fatalf("cut at %d was accepted", cut)
		}
	}
}

func TestReadBundleEncrypted(t *testing.T) {
	archive, _ := exportedBundle(t)
	plain, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	var sealed bytes.Buffer
	if err := EncryptArchive(bytes.NewReader(plain), &sealed, "s3cret", 64<<10); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "demo.tar.gz")
	if err := os.WriteFile(path, sealed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "extract")
	bundle, err := ReadBundle(context.Background(), path, dest, DefaultLimits(), "s3cret")
	if err != nil {
		t.Fatalf("ReadBundle: %v", err)
	}
	if !bundle.Encrypted || bundle.Manifest.Project != "demo" || bundle.SHA256 == "" {
		t.Fatalf("bundle = %+v", bundle)
	}
	if body, err := os.ReadFile(filepath.Join(dest, "binds", "data", "hello.txt")); err != nil ||
		string(body) != "hello bind\n" {
		t.Fatalf("bind data = %q err=%v", body, err)
	}
	if _, err := ReadBundle(context.Background(), path,
		filepath.Join(t.TempDir(), "again"), DefaultLimits(), ""); err == nil {
		t.Fatal("an encrypted bundle was read without a password")
	}
	if _, err := ReadBundle(context.Background(), path,
		filepath.Join(t.TempDir(), "third"), DefaultLimits(), "nope"); err == nil {
		t.Fatal("an encrypted bundle was read with the wrong password")
	}
}

func TestEncryptRequiresPassword(t *testing.T) {
	var out bytes.Buffer
	if err := EncryptArchive(bytes.NewReader([]byte("x")), &out, "", 4096); err == nil {
		t.Fatal("empty password was accepted")
	}
}
