// Redis read tool. This is the only fixed redis.manage dispatch.
//
// P9-2 trimmed it to reads (status, scan, value): the panel page is an overall
// status plus a read-only key browser, so there is no delete, backup or command
// action left to dispatch. argv is assembled from a fixed command vocabulary,
// never a shell or a panel-supplied string.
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
	"path/filepath"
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

// redisManager is the local Redis backend plus the conn seam future remote
// connections plug into. Every method carries the parsed ?conn= value: an empty
// conn is the local instance, a non-empty one currently answers
// redis_connection_not_found inside agentRedis.
type redisManager interface {
	Status(context.Context, int, string) (protocol.RedisStatus, error)
	Scan(context.Context, int, string, string, string) (protocol.RedisScanResult, error)
	Value(context.Context, int, string, string) (protocol.RedisValue, error)
	Create(context.Context, int, string, protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error)
	Update(context.Context, int, string, protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error)
	DeleteKeys(context.Context, int, string, protocol.RedisDeleteKeysRequest) (protocol.RedisDeleteResult, error)
	Expire(context.Context, int, string, protocol.RedisExpireRequest) (protocol.RedisExpireResult, error)
	Flush(context.Context, int, string, string) (protocol.RedisFlushResult, error)
	Backup(context.Context, string) (protocol.RedisBackup, error)
	ListBackups(context.Context, string) (protocol.RedisBackupList, error)
	DeleteBackup(context.Context, string, string, string) (protocol.RedisBackupDeleteResult, error)
	OpenBackup(context.Context, string, string) (*os.File, os.FileInfo, error)
	ListConnections(context.Context) (protocol.RedisConnectionList, error)
	CreateConnection(context.Context, protocol.RedisConnectionInput) (protocol.RedisConnection, error)
	DeleteConnection(context.Context, string) error
}

type agentRedis struct {
	client        *redisctl.Client
	dataDir       string
	now           func() time.Time
	lock          *sync.Mutex
	publish       func(dir, file string) error
	remoteFactory func(redisConnectionRecord) *redisctl.Client
	pingFn        func(context.Context, *redisctl.Client) error
	resolveHost   func(context.Context, string) error
}

func newAgentRedis(root, secretPath string) *agentRedis {
	if strings.TrimSpace(root) == "" {
		root = paths.Root()
	}
	if secretPath == "" {
		secretPath = filepath.Join(root, "data", "redis", "redis.pass")
	}
	client := redisctl.NewClient(redisctl.Options{
		CLI:        filepath.Join(paths.AppCurrent("redis"), "sbin", "redis-cli"),
		Socket:     filepath.Join(paths.RunDir(), "redis", "redis.sock"),
		SecretPath: secretPath,
		Executor:   redisCLIExecutor{},
	})
	return &agentRedis{
		client: client, dataDir: root, now: time.Now,
		lock: &redisBackupMu, publish: publishRedisBackup,
	}
}

// execRedisTool is the fixed dispatch entry point. agent.go calls it for every
// tool call whose name is protocol.RedisTool.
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
	actionCtx, cancel := redisActionContext(ctx)
	defer cancel()
	data, err := dispatchRedis(actionCtx, mgr, req, "")
	if err != nil {
		return redisErrorFrame(id, err), true
	}
	return redisFrame(id, true, "", "", data), true
}

func dispatchRedis(ctx context.Context, mgr redisManager, req protocol.RedisManageRequest,
	conn string) (any, error) {
	if mgr == nil {
		return nil, redisctl.Coded(protocol.CodeRedisUnavailable, "Redis 管理器未初始化")
	}
	switch req.Action {
	case protocol.RedisActionStatus:
		return mgr.Status(ctx, 0, conn)
	case protocol.RedisActionScan:
		return mgr.Scan(ctx, req.DB, conn, req.Match, req.Cursor)
	case protocol.RedisActionValue:
		return mgr.Value(ctx, req.DB, conn, req.Key)
	default:
		return nil, redisctl.Coded(protocol.CodeRedisUnsupported, "不支持的 Redis 操作")
	}
}

// redisActionContext is the read budget: INFO plus DBSIZE, one SCAN page or one
// bounded key read all finish well inside 20s or are reported as a timeout.
func redisActionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, 20*time.Second)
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

// Status reports the overview of the selected target. The socket path comes
// from the fixed local layout rather than from INFO, which never reports it;
// the TCP port does come from INFO (0 when Redis only listens on the socket).
func (r *agentRedis) Status(ctx context.Context, _ int, conn string) (protocol.RedisStatus, error) {
	var status protocol.RedisStatus
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return status, err
	}
	status, err = client.Status(ctx)
	if err != nil {
		return status, err
	}
	status.Socket = client.SocketPath()
	return status, nil
}

func (r *agentRedis) Scan(ctx context.Context, db int, conn, match, cursor string) (protocol.RedisScanResult, error) {
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return protocol.RedisScanResult{}, err
	}
	return client.ScanDB(ctx, db, match, cursor)
}

func (r *agentRedis) Value(ctx context.Context, db int, conn, key string) (protocol.RedisValue, error) {
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return protocol.RedisValue{}, err
	}
	return client.ValueDB(ctx, db, key)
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
