// Redis management tool. This is the only fixed redis.manage dispatch.
//
// starts; argv is assembled from a fixed command vocabulary, never a shell or
// a panel-supplied string.
//
//lint:allow-exec the packaged redis-cli is the single process this file
package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"saopanel/internal/paths"
	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

const (
	redisToolName       = protocol.RedisTool
	redisOutputMaxBytes = 8 << 20
)

var redisBackupMu sync.Mutex

type redisManager interface {
	Status(context.Context) (protocol.RedisStatus, error)
	Scan(context.Context, string, string) (protocol.RedisScanResult, error)
	Value(context.Context, string) (protocol.RedisValue, error)
	Delete(context.Context, string, string) (protocol.RedisDeleteResult, error)
	Backup(context.Context) (protocol.RedisBackup, error)
	ListBackups(context.Context) (protocol.RedisBackupList, error)
}

type agentRedis struct {
	client  *redisctl.Client
	dataDir string
	now     func() time.Time
	lock    *sync.Mutex
}

func newAgentRedis(dataDir, secretPath string) *agentRedis {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = paths.Root()
	}
	if secretPath == "" {
		secretPath = filepath.Join(dataDir, "data", "redis", "redis.pass")
	}
	client := redisctl.NewClient(redisctl.Options{
		CLI:        filepath.Join(paths.AppCurrent("redis"), "sbin", "redis-cli"),
		Socket:     filepath.Join(paths.RunDir(), "redis", "redis.sock"),
		SecretPath: secretPath,
		Executor:   redisCLIExecutor{},
	})
	return &agentRedis{
		client: client, dataDir: dataDir, now: time.Now, lock: &redisBackupMu,
	}
}

// execRedisTool is the fixed dispatch entry point. agent.go will call it once
// the mainline wires the tool; keeping it separate makes that one-line change
// mechanical.
func (a *Agent) execRedisTool(ctx context.Context, id string, call *protocol.ToolCall) (protocol.Frame, bool) {
	if call == nil || call.Tool != redisToolName {
		return protocol.Frame{}, false
	}
	return execRedisToolWith(ctx, id, call, a.redisManager())
}

func (a *Agent) redisManager() *agentRedis {
	root := strings.TrimSpace(a.opts.Root)
	if strings.TrimSpace(root) == "" {
		root = strings.TrimSpace(a.opts.DataDir)
	}
	if root == "" {
		root = paths.Root()
	}
	return newAgentRedis(root, filepath.Join(root, "data", "redis", "redis.pass"))
}

func execRedisToolWith(ctx context.Context, id string, call *protocol.ToolCall, mgr redisManager) (protocol.Frame, bool) {
	if call == nil || call.Tool != redisToolName {
		return protocol.Frame{}, false
	}
	var req protocol.RedisManageRequest
	if err := decodeStrict(call.Args, &req); err != nil {
		return redisFrame(id, false, "args_invalid", err.Error(), nil), true
	}
	if err := redisctl.NormalizeManageRequest(&req); err != nil {
		return redisErrorFrame(id, err), true
	}
	actionCtx, cancel := redisActionContext(ctx, req.Action)
	defer cancel()
	data, err := dispatchRedis(actionCtx, mgr, req)
	if err != nil {
		return redisErrorFrame(id, err), true
	}
	return redisFrame(id, true, "", "", data), true
}

func dispatchRedis(ctx context.Context, mgr redisManager, req protocol.RedisManageRequest) (any, error) {
	if mgr == nil {
		return nil, redisctl.Coded(protocol.CodeRedisUnavailable, "Redis 管理器未初始化")
	}
	switch req.Action {
	case protocol.RedisActionStatus:
		return mgr.Status(ctx)
	case protocol.RedisActionScan:
		return mgr.Scan(ctx, req.Match, req.Cursor)
	case protocol.RedisActionValue:
		return mgr.Value(ctx, req.Key)
	case protocol.RedisActionDelete:
		return mgr.Delete(ctx, req.Key, req.Confirm)
	case protocol.RedisActionBackup:
		return mgr.Backup(ctx)
	case protocol.RedisActionListBackups:
		return mgr.ListBackups(ctx)
	default:
		return nil, redisctl.Coded(protocol.CodeRedisUnsupported, "不支持的 Redis 操作")
	}
}

func redisActionContext(ctx context.Context, action string) (context.Context, context.CancelFunc) {
	timeout := 20 * time.Second
	if action == protocol.RedisActionBackup {
		timeout = 15 * time.Minute
	}
	return context.WithTimeout(ctx, timeout)
}

func redisErrorFrame(id string, err error) protocol.Frame {
	code := redisctl.CodeOf(err)
	if code == "" {
		if errors.Is(err, context.DeadlineExceeded) {
			code = protocol.CodeRedisTimeout
		} else {
			code = protocol.CodeRedisError
		}
	}
	return redisFrame(id, false, code, err.Error(), nil)
}

func redisFrame(id string, ok bool, code, msg string, data any) protocol.Frame {
	var raw []byte
	if data != nil {
		encoded, err := json.Marshal(data)
		if err != nil {
			ok, code, msg = false, "internal", err.Error()
		} else {
			raw = encoded
		}
	}
	return protocol.Frame{Type: protocol.TypeToolResult, ID: id, ToolResult: &protocol.ToolResult{
		OK: ok, Code: code, Msg: msg, Data: raw,
	}}
}

func (r *agentRedis) Status(ctx context.Context) (protocol.RedisStatus, error) {
	return r.client.Status(ctx)
}

func (r *agentRedis) Scan(ctx context.Context, match, cursor string) (protocol.RedisScanResult, error) {
	return r.client.Scan(ctx, match, cursor)
}

func (r *agentRedis) Value(ctx context.Context, key string) (protocol.RedisValue, error) {
	return r.client.Value(ctx, key)
}

func (r *agentRedis) Delete(ctx context.Context, key, confirm string) (protocol.RedisDeleteResult, error) {
	return r.client.Delete(ctx, key, confirm)
}

func (r *agentRedis) ListBackups(context.Context) (protocol.RedisBackupList, error) {
	backups, err := redisctl.ListBackups(redisctl.BackupDir(r.dataDir))
	if err != nil {
		return protocol.RedisBackupList{}, err
	}
	return protocol.RedisBackupList{Backups: backups, Count: len(backups)}, nil
}

func (r *agentRedis) Backup(ctx context.Context) (protocol.RedisBackup, error) {
	var result protocol.RedisBackup
	if r.lock == nil || !r.lock.TryLock() {
		return result, redisctl.Coded(protocol.CodeRedisBusy, "已有 Redis 备份在进行中")
	}
	defer r.lock.Unlock()

	dir := redisctl.BackupDir(r.dataDir)
	if err := ensureRedisBackupDir(dir); err != nil {
		return result, err
	}
	temp, err := os.CreateTemp(dir, ".redis-*.tmp")
	if err != nil {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法创建 Redis 备份临时文件")
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法设置 Redis 备份权限")
	}
	if err := temp.Close(); err != nil {
		return result, redisctl.Coded(protocol.CodeRedisBackupFailed, "无法关闭 Redis 备份临时文件")
	}
	if err := r.client.BackupTo(ctx, tempPath); err != nil {
		return result, err
	}
	size, sum, err := redisctl.VerifyBackup(tempPath)
	if err != nil {
		return result, err
	}
	now := r.now().UTC()
	name := redisctl.BackupName(now)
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
	if err := publishRedisBackup(dir, final); err != nil {
		_ = os.Remove(final)
		return result, err
	}
	return protocol.RedisBackup{
		Name: name, Size: size, SHA256: sum, CreatedAt: now,
	}, nil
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

type redisCLIExecutor struct{}

func (redisCLIExecutor) Run(ctx context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = redisctl.CLIEnv(env)
	var stdout, stderr limitedBuffer
	stdout.limit, stderr.limit = redisOutputMaxBytes, redisOutputMaxBytes
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 && b.buf.Len()+len(p) > b.limit {
		return 0, errors.New("redis-cli output exceeds the limit")
	}
	return b.buf.Write(p)
}

func (b *limitedBuffer) Bytes() []byte { return b.buf.Bytes() }
