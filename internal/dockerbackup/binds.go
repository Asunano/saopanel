package dockerbackup

// A project-relative bind is copied by walking the source without following
// symlinks. The manifest hash covers a deterministic listing (name, mode,
// uid/gid, size and file bytes), so an importer can verify both the bytes and
// the metadata it is about to restore.

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// maxBundleEntries bounds one archive. It is a runtime guard, not a product
// size limit: the plan's max archive size stays 0 (unlimited).
const maxBundleEntries = 200000

type archiveNode struct {
	// ArchiveName is the slash-separated name inside the bundle.
	ArchiveName string
	// Path is the host source path.
	Path string
	Mode fs.FileMode
	UID  int
	GID  int
	Size int64
	// IsDir marks a directory entry; Size is meaningless for it.
	IsDir   bool
	ModTime time.Time
}

// scanBind walks one relative bind. The root is resolved before the call, so a
// symlink cannot move it outside the project. Symlinks and special files are
// skipped with a warning; the bundle never carries a link that could escape on
// extraction.
func scanBind(root, source string, warnings *[]string) ([]archiveNode, error) {
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	prefix := bindArchivePrefix(source)
	var nodes []archiveNode
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("bind 源不是普通文件或目录")
		}
		if err := appendBindNode(&nodes, root, "", prefix, info, false); err != nil {
			return nil, err
		}
		return nodes, nil
	}
	if err := appendBindNode(&nodes, root, "", prefix, info, true); err != nil {
		return nil, err
	}
	if err := walkBindTree(root, prefix, source, warnings, &nodes); err != nil {
		return nil, err
	}
	return nodes, nil
}

func bindArchivePrefix(source string) string {
	clean := filepath.Clean(source)
	if clean == "." {
		return "binds"
	}
	return "binds/" + filepath.ToSlash(clean)
}

func appendBindNode(nodes *[]archiveNode, path, rel, prefix string,
	info fs.FileInfo, isDir bool) error {
	name := prefix
	if rel != "" {
		name = prefix + "/" + filepath.ToSlash(rel)
	}
	trimmed := strings.TrimSuffix(name, "/")
	safe, err := safeArchiveName(trimmed)
	if err != nil {
		return err
	}
	if isDir {
		name = safe + "/"
	} else {
		name = safe
	}
	node := archiveNode{
		ArchiveName: name, Path: path, Mode: info.Mode(), Size: info.Size(),
		IsDir: isDir, ModTime: info.ModTime(),
	}
	node.UID, node.GID = fileUIDGID(info)
	*nodes = append(*nodes, node)
	if len(*nodes) > maxBundleEntries {
		return fmt.Errorf("bind 条目超过 %d 个", maxBundleEntries)
	}
	return nil
}

func walkBindTree(root, prefix, source string, warnings *[]string,
	nodes *[]archiveNode) error {
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.Type()&os.ModeSymlink != 0:
			*warnings = append(*warnings, "bind "+source+" 中的符号链接 "+rel+" 未打包")
			return nil
		case entry.IsDir():
			return appendBindNode(nodes, path, rel, prefix, info, true)
		case info.Mode().IsRegular():
			return appendBindNode(nodes, path, rel, prefix, info, false)
		default:
			*warnings = append(*warnings, "bind "+source+" 中的特殊文件 "+rel+" 未打包")
			return nil
		}
	})
}

// bindDigest hashes the sorted listing and every regular file's bytes.
func bindDigest(nodes []archiveNode) (string, int64, error) {
	sorted := append([]archiveNode(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ArchiveName < sorted[j].ArchiveName })
	h := sha256.New()
	var total int64
	for _, node := range sorted {
		kind := "f"
		// A directory's on-disk size (usually 4096) is not carried by the tar
		// header, so the listing digest records 0 for it. The importer can
		// therefore rebuild the same digest from the archive alone.
		size := node.Size
		if node.IsDir {
			kind = "d"
			size = 0
		}
		fmt.Fprintf(h, "%s\x00%s\x00%o\x00%d\x00%d\x00%d\x00", kind,
			node.ArchiveName, node.Mode.Perm(), node.UID, node.GID, size)
		if node.IsDir {
			continue
		}
		total += node.Size
		file, err := os.Open(node.Path)
		if err != nil {
			return "", 0, err
		}
		_, copyErr := io.Copy(h, file)
		closeErr := file.Close()
		if copyErr != nil {
			return "", 0, copyErr
		}
		if closeErr != nil {
			return "", 0, closeErr
		}
	}
	return hex.EncodeToString(h.Sum(nil)), total, nil
}

func writeBindNodes(tw *tar.Writer, nodes []archiveNode) error {
	sorted := append([]archiveNode(nil), nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ArchiveName < sorted[j].ArchiveName })
	for _, node := range sorted {
		header := &tar.Header{
			Name: node.ArchiveName, Mode: int64(node.Mode.Perm()),
			Uid: node.UID, Gid: node.GID, ModTime: node.ModTime,
			Format: tar.FormatPAX,
		}
		if node.IsDir {
			header.Typeflag = tar.TypeDir
		} else {
			header.Typeflag = tar.TypeReg
			header.Size = node.Size
		}
		if _, err := safeArchiveName(strings.TrimSuffix(header.Name, "/")); err != nil {
			return err
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if node.IsDir {
			continue
		}
		file, err := os.Open(node.Path)
		if err != nil {
			return err
		}
		n, copyErr := io.Copy(tw, io.LimitReader(file, node.Size))
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if n != node.Size {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

func fileUIDGID(info fs.FileInfo) (int, int) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return int(stat.Uid), int(stat.Gid)
}
