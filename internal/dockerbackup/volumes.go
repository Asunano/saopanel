package dockerbackup

// Local named volumes are packed from the daemon's own Mountpoint. The exporter
// never assumes /var/lib/docker: only the driver name and the reported path are
// trusted, and everything else (plugin volumes, a non-directory mountpoint) is
// unsupported rather than silently skipped.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"
)

func (e *Exporter) exportVolume(ctx context.Context, vol protocol.DockerVolume,
	dest string, warnings *[]string) (string, int64, error) {
	if !strings.EqualFold(strings.TrimSpace(vol.Driver), "local") {
		return "", 0, errUnsupportedVolume
	}
	mountpoint, err := volumeMountpoint(vol)
	if err != nil {
		return "", 0, err
	}
	file, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(dest)
		}
	}()
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	if err := writeVolumeTree(ctx, tw, mountpoint, vol.Name, warnings); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		_ = file.Close()
		return "", 0, err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		_ = file.Close()
		return "", 0, err
	}
	if err := gz.Close(); err != nil {
		_ = file.Close()
		return "", 0, err
	}
	if err := file.Close(); err != nil {
		return "", 0, err
	}
	ok = true
	sum, size, err := hashFile(dest)
	if err != nil {
		return "", 0, err
	}
	return sum, size, nil
}

func volumeMountpoint(vol protocol.DockerVolume) (string, error) {
	mountpoint := filepath.Clean(strings.TrimSpace(vol.Mountpoint))
	if mountpoint == "" || !filepath.IsAbs(mountpoint) {
		return "", fmt.Errorf("卷 %s 的 Mountpoint 无效", vol.Name)
	}
	info, err := os.Lstat(mountpoint)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("卷 %s 的 Mountpoint 不是普通目录", vol.Name)
	}
	return mountpoint, nil
}

func writeVolumeTree(ctx context.Context, tw *tar.Writer, mountpoint, name string,
	warnings *[]string) error {
	count := 0
	return filepath.WalkDir(mountpoint, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == mountpoint {
			return nil
		}
		count++
		if count > maxBundleEntries {
			return fmt.Errorf("卷 %s 条目超过 %d 个", name, maxBundleEntries)
		}
		rel, err := filepath.Rel(mountpoint, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.Type()&os.ModeSymlink != 0:
			*warnings = append(*warnings, "卷 "+name+" 中的符号链接 "+rel+" 未打包")
			return nil
		case entry.IsDir():
			return writeVolumeDir(tw, rel, info)
		case info.Mode().IsRegular():
			return writeVolumeFile(tw, path, rel, info)
		default:
			*warnings = append(*warnings, "卷 "+name+" 中的特殊文件 "+rel+" 未打包")
			return nil
		}
	})
}

var errUnsupportedVolume = fmt.Errorf("只支持 local driver 的命名卷")

func writeVolumeDir(tw *tar.Writer, rel string, info fs.FileInfo) error {
	name := filepath.ToSlash(rel) + "/"
	if _, err := safeArchiveName(strings.TrimSuffix(name, "/")); err != nil {
		return err
	}
	uid, gid := fileUIDGID(info)
	return tw.WriteHeader(&tar.Header{
		Name: name, Mode: int64(info.Mode().Perm()), Uid: uid, Gid: gid,
		ModTime: info.ModTime(), Typeflag: tar.TypeDir, Format: tar.FormatPAX,
	})
}

func writeVolumeFile(tw *tar.Writer, path, rel string, info fs.FileInfo) error {
	name := filepath.ToSlash(rel)
	if _, err := safeArchiveName(name); err != nil {
		return err
	}
	uid, gid := fileUIDGID(info)
	if err := tw.WriteHeader(&tar.Header{
		Name: name, Mode: int64(info.Mode().Perm()), Uid: uid, Gid: gid,
		Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg,
		Format: tar.FormatPAX,
	}); err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(tw, io.LimitReader(file, info.Size()))
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != info.Size() {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func hashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	h := sha256.New()
	n, err := io.Copy(h, file)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
