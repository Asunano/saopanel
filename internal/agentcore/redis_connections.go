package agentcore

// Stored remote Redis targets: one 0600 JSON file under <root>/state and the
// password-free views/API errors built from it. The store is agent-local and
// single-process: a package mutex serialises load/modify/save, the atomic
// write uses a same-directory temp file plus rename.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"saopanel/internal/redisctl"
	"saopanel/pkg/protocol"
)

const (
	redisConnectionsFileName      = "redis-connections.json"
	redisConnectionPingTimeout    = 5 * time.Second
	redisConnectionResolveTimeout = 3 * time.Second
	redisConnectionStoreMaxBytes  = 1 << 20
)

var redisConnectionStoreMu sync.Mutex

type redisConnectionRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Password  string `json:"password,omitempty"`
	CreatedAt string `json:"created_at"`
}

type redisConnectionFile struct {
	Connections []redisConnectionRecord `json:"connections"`
}

func redisConnectionView(rec redisConnectionRecord) protocol.RedisConnection {
	return protocol.RedisConnection{
		ID: rec.ID, Name: rec.Name, Host: rec.Host, Port: rec.Port,
		HasPassword: rec.Password != "", CreatedAt: rec.CreatedAt,
	}
}

func redisConnectionStorePath(root string) string {
	return filepath.Join(root, "state", redisConnectionsFileName)
}

func loadRedisConnections(root string) ([]redisConnectionRecord, error) {
	path := redisConnectionStorePath(root)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return []redisConnectionRecord{}, nil
	}
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法读取远程 Redis 连接配置")
	}
	if info.Size() > redisConnectionStoreMaxBytes {
		return nil, redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"远程 Redis 连接配置过大")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法读取远程 Redis 连接配置")
	}
	var file redisConnectionFile
	if err := decodeStrict(raw, &file); err != nil {
		return nil, redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"远程 Redis 连接配置格式无效")
	}
	if file.Connections == nil {
		file.Connections = []redisConnectionRecord{}
	}
	return file.Connections, nil
}

func saveRedisConnections(root string, records []redisConnectionRecord) error {
	dir := filepath.Join(root, "state")
	if err := prepareRedisConnectionDir(dir); err != nil {
		return err
	}
	if records == nil {
		records = []redisConnectionRecord{}
	}
	raw, err := json.MarshalIndent(redisConnectionFile{Connections: records}, "", "  ")
	if err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法编码远程 Redis 连接配置")
	}
	return writeRedisConnectionsFile(dir, redisConnectionStorePath(root), append(raw, '\n'))
}

func prepareRedisConnectionDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法创建远程 Redis 连接配置目录")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"远程 Redis 连接配置目录不可用")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法设置远程 Redis 连接配置目录权限")
	}
	return nil
}

func writeRedisConnectionsFile(dir, path string, raw []byte) error {
	temp, err := os.CreateTemp(dir, ".redis-connections-*.tmp")
	if err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法创建远程 Redis 连接配置临时文件")
	}
	tempPath := temp.Name()
	fail := func(msg string) error {
		_ = temp.Close()
		_ = os.Remove(tempPath)
		return redisctl.Coded(protocol.CodeRedisConnectionFailed, msg)
	}
	if err := temp.Chmod(0o600); err != nil {
		return fail("无法设置远程 Redis 连接配置权限")
	}
	if _, err := temp.Write(raw); err != nil {
		return fail("无法写入远程 Redis 连接配置")
	}
	if err := temp.Sync(); err != nil {
		return fail("无法同步远程 Redis 连接配置")
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法关闭远程 Redis 连接配置临时文件")
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法发布远程 Redis 连接配置")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法设置远程 Redis 连接配置权限")
	}
	return nil
}

func findRedisConnectionIndex(records []redisConnectionRecord, id string) int {
	for i := range records {
		if records[i].ID == id {
			return i
		}
	}
	return -1
}

// ListConnections returns password-free views ordered as stored.
func (r *agentRedis) ListConnections(_ context.Context) (protocol.RedisConnectionList, error) {
	redisConnectionStoreMu.Lock()
	records, err := loadRedisConnections(r.redisRoot())
	redisConnectionStoreMu.Unlock()
	if err != nil {
		return protocol.RedisConnectionList{}, err
	}
	out := make([]protocol.RedisConnection, 0, len(records))
	for _, rec := range records {
		out = append(out, redisConnectionView(rec))
	}
	return protocol.RedisConnectionList{Connections: out}, nil
}

// CreateConnection validates syntax, refuses cloud metadata targets, tests PING
// and only then stores the record atomically.
func (r *agentRedis) CreateConnection(ctx context.Context,
	in protocol.RedisConnectionInput) (protocol.RedisConnection, error) {
	var view protocol.RedisConnection
	if err := redisctl.NormalizeConnectionInput(&in); err != nil {
		return view, err
	}
	if err := r.ensureRedisConnectionFree(in.ID); err != nil {
		return view, err
	}
	if err := r.validateRedisConnectionHost(ctx, in.Host); err != nil {
		return view, err
	}
	rec := redisConnectionRecord{
		ID: in.ID, Name: in.Name, Host: in.Host, Port: in.Port,
		Password: in.Password, CreatedAt: r.connectionNow().UTC().Format(time.RFC3339),
	}
	if err := r.testRedisConnection(ctx, rec); err != nil {
		return view, err
	}
	if err := r.appendRedisConnection(rec); err != nil {
		return view, err
	}
	return redisConnectionView(rec), nil
}

func (r *agentRedis) connectionNow() time.Time {
	if r != nil && r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *agentRedis) ensureRedisConnectionFree(id string) error {
	redisConnectionStoreMu.Lock()
	defer redisConnectionStoreMu.Unlock()
	records, err := loadRedisConnections(r.redisRoot())
	if err != nil {
		return err
	}
	if findRedisConnectionIndex(records, id) >= 0 {
		return redisctl.Coded(protocol.CodeRedisConnectionExists, "同名 Redis 连接已存在")
	}
	return nil
}

func (r *agentRedis) appendRedisConnection(rec redisConnectionRecord) error {
	redisConnectionStoreMu.Lock()
	defer redisConnectionStoreMu.Unlock()
	records, err := loadRedisConnections(r.redisRoot())
	if err != nil {
		return err
	}
	if findRedisConnectionIndex(records, rec.ID) >= 0 {
		return redisctl.Coded(protocol.CodeRedisConnectionExists, "同名 Redis 连接已存在")
	}
	records = append(records, rec)
	return saveRedisConnections(r.redisRoot(), records)
}

// validateRedisConnectionHost resolves the host once before any TCP test and
// refuses every cloud metadata endpoint (matching the net probe boundary).
func (r *agentRedis) validateRedisConnectionHost(ctx context.Context, host string) error {
	resolve := r.resolveHost
	if resolve == nil {
		resolve = func(ctx context.Context, host string) error {
			_, err := resolveAllowedNetIPs(ctx, host)
			return err
		}
	}
	resolveCtx, cancel := context.WithTimeout(ctx, redisConnectionResolveTimeout)
	defer cancel()
	err := resolve(resolveCtx, host)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errNetTargetBlocked):
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"目标地址是云元数据地址，已禁止")
	default:
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法解析远程 Redis 主机")
	}
}

func (r *agentRedis) testRedisConnection(ctx context.Context, rec redisConnectionRecord) error {
	pingCtx, cancel := context.WithTimeout(ctx, redisConnectionPingTimeout)
	defer cancel()
	if err := r.pingRedisConnection(pingCtx, rec); err != nil {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed,
			"无法连接远程 Redis（网络不可达或认证失败）")
	}
	return nil
}

func (r *agentRedis) pingRedisConnection(ctx context.Context, rec redisConnectionRecord) error {
	client := r.remoteClient(rec)
	if r.pingFn != nil {
		return r.pingFn(ctx, client)
	}
	out, err := client.Run(ctx, "PING")
	if err != nil {
		return err
	}
	if !strings.Contains(strings.ToUpper(string(out)), "PONG") {
		return redisctl.Coded(protocol.CodeRedisConnectionFailed, "远程 Redis 未返回 PONG")
	}
	return nil
}

// remoteClient builds a remote client sharing the local packaged CLI path and
// executor. Tests may inject remoteFactory.
func (r *agentRedis) remoteClient(rec redisConnectionRecord) *redisctl.Client {
	if r.remoteFactory != nil {
		return r.remoteFactory(rec)
	}
	return r.client.RemoteClient(rec.Host, rec.Port, rec.Password)
}

// DeleteConnection removes one stored target; a missing id is 404.
func (r *agentRedis) DeleteConnection(_ context.Context, id string) error {
	if err := redisctl.NormalizeConnectionID(id); err != nil {
		return err
	}
	redisConnectionStoreMu.Lock()
	defer redisConnectionStoreMu.Unlock()
	records, err := loadRedisConnections(r.redisRoot())
	if err != nil {
		return err
	}
	idx := findRedisConnectionIndex(records, id)
	if idx < 0 {
		return redisctl.Coded(protocol.CodeRedisConnectionNotFound, "远程 Redis 连接不存在")
	}
	records = append(records[:idx], records[idx+1:]...)
	return saveRedisConnections(r.redisRoot(), records)
}

// findRedisConnection returns the stored record or nil when absent.
func (r *agentRedis) findRedisConnection(id string) (*redisConnectionRecord, error) {
	redisConnectionStoreMu.Lock()
	defer redisConnectionStoreMu.Unlock()
	records, err := loadRedisConnections(r.redisRoot())
	if err != nil {
		return nil, err
	}
	idx := findRedisConnectionIndex(records, id)
	if idx < 0 {
		return nil, nil
	}
	rec := records[idx]
	return &rec, nil
}

// clientFor resolves the ?conn= target: empty is the local client, a stored id
// is a remote client, and an unknown id is the stable 404.
func (r *agentRedis) clientFor(_ context.Context, conn string) (*redisctl.Client, error) {
	id := strings.TrimSpace(conn)
	if id == "" {
		return r.client, nil
	}
	rec, err := r.findRedisConnection(id)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		return nil, redisctl.Coded(protocol.CodeRedisConnectionNotFound, "远程 Redis 连接不存在")
	}
	return r.remoteClient(*rec), nil
}
