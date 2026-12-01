package redisctl

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

// backupNamePattern is intentionally exact, not a broad "redis-*.rdb": only a
// name this package can generate is accepted for list/download.
var backupNamePattern = regexp.MustCompile(`^redis-[0-9]{8}-[0-9]{6}\.rdb$`)

// BackupDir is the panel/agent shared backup directory under the state tree
// already granted to the agent by systemd. The caller passes the installation
// root, never a partially joined backup path.
func BackupDir(root string) string {
	return filepath.Join(root, "state", "backups", "redis")
}

// BackupName formats one UTC artifact name.
func BackupName(now time.Time) string {
	return "redis-" + now.UTC().Format("20060102-150405") + ".rdb"
}

// ValidateBackupName rejects separators, traversal, symlink-friendly names and
// any name this package would not generate.
func ValidateBackupName(name string) error {
	if !backupNamePattern.MatchString(name) || filepath.Base(name) != name ||
		strings.ContainsAny(name, `/\`) {
		return Coded(protocol.CodeRedisBackupInvalid, "非法 Redis 备份名")
	}
	return nil
}

// BackupPath joins a validated name under dir and proves the result stays
// there. It does not touch the filesystem.
func BackupPath(dir, name string) (string, error) {
	if err := ValidateBackupName(name); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	rel, err := filepath.Rel(filepath.Clean(dir), path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", Coded(protocol.CodeRedisBackupInvalid, "备份路径越界")
	}
	return path, nil
}

// ListBackups reads metadata without following symlinks. A missing directory
// is an empty list; a symlinked or non-directory target is refused.
func ListBackups(dir string) ([]protocol.RedisBackup, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []protocol.RedisBackup{}, nil
	}
	if err != nil {
		return nil, Coded(protocol.CodeRedisBackupFailed, "无法读取 Redis 备份目录")
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, Coded(protocol.CodeRedisBackupInvalid, "Redis 备份目录不是普通目录")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, Coded(protocol.CodeRedisBackupFailed, "无法读取 Redis 备份目录")
	}
	out := make([]protocol.RedisBackup, 0, len(entries))
	for _, entry := range entries {
		backup, ok := backupEntry(entry)
		if ok {
			out = append(out, backup)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

func backupEntry(entry os.DirEntry) (protocol.RedisBackup, bool) {
	if entry.Type()&os.ModeSymlink != 0 || ValidateBackupName(entry.Name()) != nil {
		return protocol.RedisBackup{}, false
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() {
		return protocol.RedisBackup{}, false
	}
	return protocol.RedisBackup{
		Name: entry.Name(), Size: info.Size(), CreatedAt: info.ModTime().UTC(),
	}, true
}

// OpenBackup returns a verified regular file. The Lstat + SameFile check
// refuses a symlink and narrows a replacement race between validation and
// opening.
func OpenBackup(dir, name string) (*os.File, os.FileInfo, error) {
	path, err := BackupPath(dir, name)
	if err != nil {
		return nil, nil, err
	}
	dirInfo, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, Coded(protocol.CodeRedisBackupNotFound, "Redis 备份不存在")
	}
	if err != nil {
		return nil, nil, Coded(protocol.CodeRedisBackupFailed, "无法检查 Redis 备份目录")
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, nil, Coded(protocol.CodeRedisBackupInvalid, "Redis 备份目录不是普通目录")
	}
	linkInfo, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, Coded(protocol.CodeRedisBackupNotFound, "Redis 备份不存在")
	}
	if err != nil {
		return nil, nil, Coded(protocol.CodeRedisBackupFailed, "无法检查 Redis 备份文件")
	}
	if !linkInfo.Mode().IsRegular() || linkInfo.Size() <= 0 {
		return nil, nil, Coded(protocol.CodeRedisBackupInvalid, "Redis 备份不是非空普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, Coded(protocol.CodeRedisBackupFailed, "无法打开 Redis 备份文件")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || !os.SameFile(linkInfo, info) {
		_ = file.Close()
		return nil, nil, Coded(protocol.CodeRedisBackupInvalid, "Redis 备份文件已变化")
	}
	return file, info, nil
}

// VerifyBackup checks the RDB magic and hashes the finished file. Redis RDB
// snapshots always begin with "REDIS"; an HTML error page or empty file must
// never be published as a backup.
func VerifyBackup(path string) (int64, string, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "Redis 备份文件未生成或不是普通文件")
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "无法打开 Redis 备份文件")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "Redis 备份文件已变化")
	}
	header := make([]byte, 5)
	if _, err := io.ReadFull(file, header); err != nil || string(header) != "REDIS" {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "Redis 返回的文件不是有效 RDB")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "无法校验 Redis 备份文件")
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return 0, "", Coded(protocol.CodeRedisBackupFailed, "无法校验 Redis 备份文件")
	}
	return opened.Size(), hex.EncodeToString(hash.Sum(nil)), nil
}
