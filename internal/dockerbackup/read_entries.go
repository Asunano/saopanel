package dockerbackup

// Entry handling of the bundle reader: the classification gate, the per-file
// write and the bind routing. Every archive name is checked lexically, then
// joined and re-checked against the extraction root.

import (
	"archive/tar"
	"io"
	"os"
	"path/filepath"
	"strings"

	"saopanel/pkg/protocol"
)

// bundleReader is the mutable state of one scan.
type bundleReader struct {
	dest     string
	limits   Limits
	manifest protocol.DockerBackupManifest
	// expected maps an archive name to the hash and size the manifest claims.
	expected     map[string]expectedFile
	seen         map[string]bool
	binds        []*bindCheck
	entries      int
	total        int64
	written      int64
	free         int64
	nextFree     int64
	haveManifest bool
}

func newBundleReader(dest string, limits Limits) *bundleReader {
	return &bundleReader{dest: dest, limits: limits, seen: map[string]bool{}}
}

// entry validates one tar header, then writes the payload if it is a file.
func (r *bundleReader) entry(tr *tar.Reader, header *tar.Header) error {
	isDir := header.Typeflag == tar.TypeDir
	name, err := cleanBundleName(header.Name, isDir)
	if err != nil {
		return err
	}
	if err := checkEntryType(header); err != nil {
		return err
	}
	r.entries++
	if r.entries > r.limits.MaxEntries {
		return invalid("备份归档条目超过上限")
	}
	if !r.haveManifest {
		return r.firstEntry(tr, header, name)
	}
	return r.namedEntry(tr, header, name)
}

func (r *bundleReader) namedEntry(tr *tar.Reader, header *tar.Header, name string) error {
	trimmed := strings.TrimSuffix(name, "/")
	switch {
	case trimmed == bundleManifestName:
		return invalid("备份归档含重复的 manifest.json")
	case strings.HasPrefix(trimmed, "compose/"):
		return r.fileEntry(tr, header, name, "compose")
	case strings.HasPrefix(trimmed, "images/"):
		return r.fileEntry(tr, header, name, "image")
	case strings.HasPrefix(trimmed, "volumes/"):
		return r.fileEntry(tr, header, name, "volume")
	case trimmed == "binds" || strings.HasPrefix(trimmed, "binds/"):
		return r.bindEntry(tr, header, name)
	default:
		return invalid("备份归档含未在清单中的条目：" + trimmed)
	}
}

// firstEntry requires manifest.json and installs the expected-file index.
func (r *bundleReader) firstEntry(tr *tar.Reader, header *tar.Header, name string) error {
	if strings.TrimSuffix(name, "/") != bundleManifestName || header.Typeflag != tar.TypeReg {
		return invalid("备份归档的第一个条目必须是 manifest.json")
	}
	if header.Size > maxManifestBytes {
		return invalid("manifest.json 超过 1 MiB")
	}
	body := make([]byte, 0, 4096)
	buffer := make([]byte, 32<<10)
	for {
		n, err := tr.Read(buffer)
		if n > 0 {
			if int64(len(body)+n) > maxManifestBytes {
				return invalid("manifest.json 超过 1 MiB")
			}
			body = append(body, buffer[:n]...)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return invalid("manifest.json 读取失败")
		}
	}
	if len(body) == 0 {
		return invalid("manifest.json 为空")
	}
	manifest, err := parseManifest(body)
	if err != nil {
		return err
	}
	r.manifest = manifest
	r.expected = expectedFiles(manifest)
	r.binds = newBindChecks(manifest.Binds)
	r.haveManifest = true
	r.free, _ = r.limits.FreeSpace(r.dest)
	return nil
}

// fileEntry accepts one manifest-listed regular file (a compose side file, an
// image tar or a volume tar.gz).
func (r *bundleReader) fileEntry(tr *tar.Reader, header *tar.Header, name, kind string) error {
	expected, ok := r.expected[name]
	if !ok || expected.Kind != kind {
		return invalid("备份归档含未在清单中的条目：" + name)
	}
	if header.Typeflag == tar.TypeDir {
		return invalid("备份归档的 " + kind + " 条目不能是目录：" + name)
	}
	if header.Size != expected.Bytes {
		return invalid("备份归档的 " + kind + " 大小与清单不符：" + name)
	}
	return r.writeExpected(tr, header, name, expected, nil)
}

func (r *bundleReader) writeExpected(tr *tar.Reader, header *tar.Header, name string,
	expected expectedFile, sink io.Writer) error {
	target, err := bundleTarget(r.dest, name)
	if err != nil {
		return err
	}
	if err := r.reserve(header.Size); err != nil {
		return err
	}
	digest, err := writeEntryFile(tr, target, header, sink)
	if err != nil {
		return err
	}
	if digest != expected.SHA256 {
		return invalid("文件 SHA256 与清单不符：" + name)
	}
	r.seen[name] = true
	return nil
}

// bindEntry routes one bind payload to its manifest bind and hashes it into
// the deterministic listing digest the exporter recorded.
func (r *bundleReader) bindEntry(tr *tar.Reader, header *tar.Header, name string) error {
	check := matchBind(r.binds, name)
	if check == nil {
		return invalid("备份归档含未在清单中的 bind 条目：" + name)
	}
	target, err := bundleTarget(r.dest, name)
	if err != nil {
		return err
	}
	if header.Typeflag == tar.TypeDir {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return coded(err, "创建 bind 暂存目录失败")
		}
		if err := os.Chmod(target, os.FileMode(header.Mode&0o777)); err != nil {
			return coded(err, "设置 bind 目录权限失败")
		}
		check.addDir(name, header)
		return nil
	}
	if err := r.reserve(header.Size); err != nil {
		return err
	}
	check.beginFile(name, header)
	if _, err := writeEntryFile(tr, target, header, check.hasher); err != nil {
		return err
	}
	check.endFile(header.Size)
	return nil
}

// reserve checks the uncompressed budget and the free-space floor.
func (r *bundleReader) reserve(size int64) error {
	if size < 0 {
		return invalid("备份归档含非法条目大小")
	}
	r.total += size
	if r.limits.MaxBytes > 0 && r.total > r.limits.MaxBytes {
		return invalid("备份归档解压后超过配置上限")
	}
	if r.free > 0 && r.written+size+r.limits.ReserveBytes > r.free {
		return invalid("目标磁盘剩余空间不足，导入已停止")
	}
	r.written += size
	if r.written >= r.nextFree {
		r.free, _ = r.limits.FreeSpace(r.dest)
		r.nextFree = r.written + freeCheckEvery
	}
	return nil
}

func (r *bundleReader) finish() error {
	if !r.haveManifest {
		return invalid("备份归档缺少 manifest.json")
	}
	for name, expected := range r.expected {
		if expected.Kind == "bind" {
			continue
		}
		if !r.seen[name] {
			return invalid("备份归档缺少清单声明的文件：" + name)
		}
	}
	for _, check := range r.binds {
		if err := check.verify(); err != nil {
			return err
		}
	}
	return nil
}

// bundleTarget resolves an archive name inside dest and re-checks containment
// after the join, so a name that slipped through the lexical check cannot
// still escape.
func bundleTarget(dest, name string) (string, error) {
	trimmed := strings.TrimSuffix(filepath.ToSlash(name), "/")
	target := filepath.Join(dest, filepath.FromSlash(trimmed))
	if !pathWithin(dest, target) {
		return "", invalid("备份归档条目越界")
	}
	return target, nil
}

// cleanBundleName is the lexical gate. It rejects absolute names, backslashes,
// dot segments, control characters and an empty name.
func cleanBundleName(raw string, isDir bool) (string, error) {
	slash := filepath.ToSlash(raw)
	trimmed := strings.TrimSuffix(slash, "/")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") || strings.Contains(raw, `\`) {
		return "", invalid("备份归档条目名无效")
	}
	// Reject the segments instead of letting path.Clean rewrite them: an
	// archive that says "a/../b" is not the same entry as "b", and the writer
	// never produces one.
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return "", invalid("备份归档条目名越界")
		}
	}
	name := trimmed
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return "", invalid("备份归档条目名越界")
		}
	}
	for _, ch := range name {
		if ch < 0x20 || ch == 0x7f {
			return "", invalid("备份归档条目名含控制字符")
		}
	}
	if isDir {
		name += "/"
	}
	return name, nil
}
