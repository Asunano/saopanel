package dockerbackup

// Archive publication: write the plain tar.gz, optionally seal it with
// EncryptArchive, then hard-link it under a timestamped name. The temp file is
// removed on every failure path, so a failed export never leaves a half bundle.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"saopanel/pkg/protocol"
)

func (e *Exporter) publish(ctx context.Context, backupDir string, compose []composeFile,
	images []stagedImage, volumes []stagedVolume, binds []stagedBind,
	manifest []byte, doc protocol.DockerBackupManifest, password string) (Result, error) {
	temp, err := os.CreateTemp(backupDir, ".export-*.tar.gz")
	if err != nil {
		return Result{}, coded(err, "创建备份临时文件失败")
	}
	tempPath := temp.Name()
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return Result{}, coded(err, "创建备份临时文件失败")
	}
	_ = os.Remove(tempPath)
	published := false
	defer func() {
		if !published {
			_ = os.Remove(tempPath)
		}
	}()
	if err := writeArchive(ctx, tempPath, manifest, compose, images, volumes, binds); err != nil {
		return Result{}, coded(err, "写入备份归档失败")
	}
	encrypted := password != ""
	extension := ".tar.gz"
	if encrypted {
		sealed, err := encryptArchiveFile(backupDir, tempPath, password)
		if err != nil {
			return Result{}, err
		}
		_ = os.Remove(tempPath)
		tempPath = sealed
		extension = ".tar.gz.enc"
	}
	final, name, err := linkArchive(backupDir, tempPath, doc.CreatedAt, extension)
	if err != nil {
		return Result{}, err
	}
	published = true
	sum, bytes, err := hashFile(final)
	if err != nil {
		return Result{}, coded(err, "读取备份归档失败")
	}
	return Result{Name: name, Archive: final, Bytes: bytes, SHA256: sum,
		Encrypted: encrypted, Manifest: doc}, nil
}

// encryptArchiveFile streams the finished tar.gz through EncryptArchive into a
// sibling temp file. Only the sealed temp name leaves the function; the plain
// temp is removed by the caller so a failed encryption leaves no readable
// bundle behind.
func encryptArchiveFile(dir, plainPath, password string) (string, error) {
	src, err := os.Open(plainPath)
	if err != nil {
		return "", coded(err, "读取备份归档失败")
	}
	defer src.Close()
	dst, err := os.CreateTemp(dir, ".export-*.tar.gz.enc")
	if err != nil {
		return "", coded(err, "创建加密归档失败")
	}
	sealedPath := dst.Name()
	ok := false
	defer func() {
		if !ok {
			_ = dst.Close()
			_ = os.Remove(sealedPath)
		}
	}()
	if err := EncryptArchive(src, dst, password, 0); err != nil {
		return "", coded(err, "加密备份归档失败")
	}
	if err := dst.Sync(); err != nil {
		return "", coded(err, "写入加密归档失败")
	}
	if err := dst.Close(); err != nil {
		return "", coded(err, "写入加密归档失败")
	}
	ok = true
	return sealedPath, nil
}

// linkArchive publishes the temp file without ever overwriting an earlier
// export. A same-second collision gets -1, -2, ... on the timestamp.
func linkArchive(dir, tempPath, createdAt, extension string) (string, string, error) {
	at, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		at = time.Now().UTC()
	}
	base := at.Format("20060102-150405")
	for i := 0; i < 100; i++ {
		candidate := base
		if i > 0 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		name := candidate + extension
		final := filepath.Join(dir, name)
		err := os.Link(tempPath, final)
		if err == nil {
			_ = os.Remove(tempPath)
			return final, name, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return "", "", coded(err, "发布备份归档失败")
	}
	return "", "", invalid("同一秒的备份过多")
}
