package dockerbackup

// P12-3: the bundle reader. An uploaded archive is untrusted input, so it is
// validated by streaming it exactly once into an agent-owned staging directory:
// the manifest is the first entry, every other entry must be named by it, every
// byte is hashed, and only regular files and directories are accepted. A
// symlink, a hardlink, a device, a setuid bit, an absolute name or a dot-dot
// segment aborts the read before the caller may write anything outside the
// staging tree.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"saopanel/pkg/protocol"
)

const (
	bundleManifestName = "manifest.json"
	// maxManifestBytes bounds the one entry that is read into memory.
	maxManifestBytes = 1 << 20
	// reserveFreeBytes is the floor the extractor keeps free on the target
	// filesystem. It is a runtime guard, not a product size limit: the archive
	// size limit itself is 0 (unlimited) per the P12 decision.
	reserveFreeBytes = 256 << 20
	// freeCheckEvery is how often the streaming write re-probes free space.
	freeCheckEvery = 64 << 20
)

// Limits are the runtime guards of one read. MaxBytes 0 means no product cap;
// the disk guard still applies.
type Limits struct {
	MaxEntries   int
	MaxBytes     int64
	ReserveBytes int64
	FreeSpace    func(path string) (int64, error)
}

// DefaultLimits is the production configuration: no archive-size cap, the
// documented entry bound, and the statfs guard.
func DefaultLimits() Limits {
	return Limits{
		MaxEntries: maxBundleEntries, MaxBytes: 0,
		ReserveBytes: reserveFreeBytes, FreeSpace: DiskFree,
	}
}

// Bundle is a validated archive and its extraction root. Both paths are
// agent-owned; the caller never derives a host path from the manifest.
type Bundle struct {
	Archive    string
	ExtractDir string
	Bytes      int64
	SHA256     string
	Manifest   protocol.DockerBackupManifest
	Encrypted  bool
}

// ReadBundle validates archivePath and materialises it under dest. dest must
// be a fresh directory owned by the agent; it is removed when validation
// fails.
func ReadBundle(ctx context.Context, archivePath, dest string, limits Limits,
	password string) (Bundle, error) {
	archivePath = filepath.Clean(archivePath)
	info, err := os.Lstat(archivePath)
	if err != nil || !info.Mode().IsRegular() {
		return Bundle{}, invalid("备份归档不存在或不是普通文件")
	}
	limits = normalizeLimits(limits)
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return Bundle{}, coded(err, "创建导入暂存目录失败")
	}
	stream, encrypted, err := openArchiveStream(archivePath, password)
	if err != nil {
		return Bundle{}, cleanupBundle(dest, err)
	}
	defer stream.Close()
	manifest, err := scanArchive(ctx, stream, dest, limits)
	if err != nil {
		return Bundle{}, cleanupBundle(dest, err)
	}
	return Bundle{
		Archive: archivePath, ExtractDir: dest, Bytes: info.Size(),
		SHA256: stream.digest(), Manifest: manifest, Encrypted: encrypted,
	}, nil
}

func normalizeLimits(limits Limits) Limits {
	if limits.MaxEntries <= 0 {
		limits.MaxEntries = maxBundleEntries
	}
	if limits.FreeSpace == nil {
		limits.FreeSpace = DiskFree
	}
	if limits.ReserveBytes <= 0 {
		limits.ReserveBytes = reserveFreeBytes
	}
	return limits
}

func cleanupBundle(dest string, cause error) error {
	_ = os.RemoveAll(dest)
	return cause
}

// archiveStream is one open archive: the reader the tar decoder consumes and
// the SHA256 of the bytes it consumed.
type archiveStream struct {
	io.Reader
	file      *os.File
	hasher    io.Writer
	encrypted bool
}

func (s *archiveStream) Close() error {
	if s.file == nil {
		return nil
	}
	return s.file.Close()
}

func (s *archiveStream) digest() string {
	sum, ok := s.hasher.(interface{ Sum([]byte) []byte })
	if !ok {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// openArchiveStream sniffs the first bytes. A plain bundle is one gzip member
// of a tar; the encrypted container is recognised by its own magic and is
// unwrapped before gzip. The hash covers the bytes on disk in both cases.
func openArchiveStream(archivePath, password string) (*archiveStream, bool, error) {
	file, err := os.Open(archivePath)
	if err != nil {
		return nil, false, coded(err, "读取备份归档失败")
	}
	magic := make([]byte, len(bundleMagic))
	n, _ := io.ReadFull(file, magic)
	encrypted := n == len(bundleMagic) && string(magic) == string(bundleMagic)
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, false, coded(err, "读取备份归档失败")
	}
	hasher := sha256.New()
	source := io.TeeReader(file, hasher)
	var body io.Reader = source
	if encrypted {
		body, err = openEncryptedStream(source, password)
		if err != nil {
			_ = file.Close()
			return nil, true, err
		}
	}
	gz, err := gzip.NewReader(body)
	if err != nil {
		_ = file.Close()
		return nil, encrypted, invalid("备份归档不是有效的 gzip")
	}
	return &archiveStream{Reader: gz, file: file, hasher: hasher}, encrypted, nil
}

// scanArchive walks the tar stream and returns the accepted manifest.
func scanArchive(ctx context.Context, source io.Reader, dest string,
	limits Limits) (protocol.DockerBackupManifest, error) {
	tarReader := tar.NewReader(source)
	reader := newBundleReader(dest, limits)
	for {
		if err := ctx.Err(); err != nil {
			return protocol.DockerBackupManifest{}, err
		}
		header, err := tarReader.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return protocol.DockerBackupManifest{}, invalid("备份归档已损坏：" + err.Error())
		}
		if err := reader.entry(tarReader, header); err != nil {
			return protocol.DockerBackupManifest{}, err
		}
	}
	if err := reader.finish(); err != nil {
		return protocol.DockerBackupManifest{}, err
	}
	return reader.manifest, nil
}
