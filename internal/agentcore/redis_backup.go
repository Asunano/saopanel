package agentcore

// Redis RDB backups: the local artifact directory, the single-flight creation
// flow (redis-cli --rdb into a 0600 temp file, RDB magic check, rename and
// chown to the panel account) and the list/open/delete operations behind the
// v1 backup routes. Backup artifacts stay in the shared local directory; the
// selected conn only chooses which Redis target redis-cli --rdb talks to.

import (
	"context"
	"errors"
	"os"
	"os/user"
	"strconv"
	"sync"
	"time"

	"saopanel/internal/paths"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

var redisBackupMu sync.Mutex

func (r *agentRedis) Backup(ctx context.Context, conn string) (protocol.RedisBackup, error) {
	var result protocol.RedisBackup
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	lock := r.lock
	if lock == nil {
		lock = &redisBackupMu
	}
	if !lock.TryLock() {
		return result, redisctl.Coded(protocol.CodeRedisBusy, "已有 Redis 备份在进行中")
	}
	defer lock.Unlock()
	dir := redisctl.BackupDir(r.redisRoot())
	if err := ensureRedisBackupDir(dir); err != nil {
		return result, err
	}
	tempPath, err := createRedisBackupTemp(dir)
	if err != nil {
		return result, err
	}
	defer os.Remove(tempPath)
	if err := client.BackupTo(ctx, tempPath); err != nil {
		return result, err
	}
	return r.finishRedisBackup(dir, tempPath)
}

func (r *agentRedis) finishRedisBackup(dir, tempPath string) (protocol.RedisBackup, error) {
	var result protocol.RedisBackup
	size, sum, err := redisctl.VerifyBackup(tempPath)
	if err != nil {
		return result, err
	}
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	created := now().UTC()
	name := redisctl.BackupName(created)
	final, err := redisctl.BackupPath(dir, name)
	if err != nil {
		return result, err
	}
	if _, err := os.Lstat(final); err == nil {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "同名 Redis 备份已存在")
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法检查 Redis 备份目标")
	}
	if err := os.Rename(tempPath, final); err != nil {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法发布 Redis 备份文件")
	}
	if err := os.Chmod(final, 0o600); err != nil {
		_ = os.Remove(final)
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法设置 Redis 备份权限")
	}
	publish := r.publish
	if publish == nil {
		publish = publishRedisBackup
	}
	if err := publish(dir, final); err != nil {
		_ = os.Remove(final)
		return result, err
	}
	return protocol.RedisBackup{Name: name, Size: size, SHA256: sum, CreatedAt: created}, nil
}

func (r *agentRedis) ListBackups(ctx context.Context, conn string) (protocol.RedisBackupList, error) {
	if _, err := r.clientFor(ctx, conn); err != nil {
		return protocol.RedisBackupList{}, err
	}
	backups, err := redisctl.ListBackups(redisctl.BackupDir(r.redisRoot()))
	if err != nil {
		return protocol.RedisBackupList{}, err
	}
	if backups == nil {
		backups = []protocol.RedisBackup{}
	}
	return protocol.RedisBackupList{Backups: backups, Count: len(backups)}, nil
}

func (r *agentRedis) DeleteBackup(ctx context.Context, conn, name, confirm string) (protocol.RedisBackupDeleteResult, error) {
	var result protocol.RedisBackupDeleteResult
	if _, err := r.clientFor(ctx, conn); err != nil {
		return result, err
	}
	if err := redisctl.NormalizeBackupDelete(name, confirm); err != nil {
		return result, err
	}
	path, err := r.backupDeletePath(name)
	if err != nil {
		return result, err
	}
	if err := os.Remove(path); err != nil {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法删除 Redis 备份文件")
	}
	return protocol.RedisBackupDeleteResult{Deleted: true}, nil
}

func (r *agentRedis) backupDeletePath(name string) (string, error) {
	dir := redisctl.BackupDir(r.redisRoot())
	dirInfo, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", redisctl.Coded(protocol.CodeRedisBackupNotFound, "Redis 备份不存在")
	}
	if err != nil {
		return "", redisctl.Coded(protocol.CodeRedisBackupFailed, "无法检查 Redis 备份目录")
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return "", redisctl.Coded(protocol.CodeRedisBackupInvalid, "Redis 备份目录不是普通目录")
	}
	path, err := redisctl.BackupPath(dir, name)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", redisctl.Coded(protocol.CodeRedisBackupNotFound, "Redis 备份不存在")
	}
	if err != nil {
		return "", redisctl.Coded(protocol.CodeRedisBackupFailed, "无法检查 Redis 备份文件")
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", redisctl.Coded(protocol.CodeRedisBackupInvalid, "Redis 备份不是普通文件")
	}
	return path, nil
}

func (r *agentRedis) OpenBackup(ctx context.Context, conn, name string) (*os.File, os.FileInfo, error) {
	if _, err := r.clientFor(ctx, conn); err != nil {
		return nil, nil, err
	}
	return redisctl.OpenBackup(redisctl.BackupDir(r.redisRoot()), name)
}

func (r *agentRedis) redisRoot() string {
	if r != nil && r.dataDir != "" {
		return r.dataDir
	}
	return paths.Root()
}

func ensureRedisBackupDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return redisctl.Coded(protocol.CodeRedisBackupFailed, "无法创建 Redis 备份目录")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return redisctl.Coded(protocol.CodeRedisBackupInvalid, "Redis 备份目录不是普通目录")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return redisctl.Coded(protocol.CodeRedisBackupFailed, "无法设置 Redis 备份目录权限")
	}
	return nil
}

func createRedisBackupTemp(dir string) (string, error) {
	temp, err := os.CreateTemp(dir, ".redis-*.tmp")
	if err != nil {
		return "", redisctl.Coded(protocol.CodeRedisBackupFailed, "无法创建 Redis 备份临时文件")
	}
	tempPath := temp.Name()
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		_ = os.Remove(tempPath)
		return "", redisctl.Coded(protocol.CodeRedisBackupFailed, "无法设置 Redis 备份权限")
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return "", redisctl.Coded(protocol.CodeRedisBackupFailed, "无法关闭 Redis 备份临时文件")
	}
	return tempPath, nil
}

func publishRedisBackup(dir, file string) error {
	account, err := user.Lookup("saopanel")
	if err != nil {
		return redisctl.Coded(protocol.CodeRedisBackupFailed,
			"无法定位 saopanel 用户，Redis 备份未发布")
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil || uid < 0 {
		return redisctl.Coded(protocol.CodeRedisBackupFailed,
			"saopanel 用户 UID 无效，Redis 备份未发布")
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil || gid < 0 {
		return redisctl.Coded(protocol.CodeRedisBackupFailed,
			"saopanel 用户 GID 无效，Redis 备份未发布")
	}
	if err := os.Chown(dir, uid, gid); err != nil {
		return redisctl.Coded(protocol.CodeRedisBackupFailed,
			"无法把 Redis 备份目录交给 saopanel 用户")
	}
	if err := os.Chown(file, uid, gid); err != nil {
		return redisctl.Coded(protocol.CodeRedisBackupFailed,
			"无法把 Redis 备份文件交给 saopanel 用户")
	}
	return nil
}
