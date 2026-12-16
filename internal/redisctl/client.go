package redisctl

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

// Executor runs the packaged redis-cli. The agent implements this with
// os/exec; redisctl only assembles a fixed argv and an environment containing
// REDISCLI_AUTH. The environment is never included in errors.
type Executor interface {
	Run(ctx context.Context, name string, args []string, env []string) (stdout, stderr []byte, err error)
}

// RemoteTarget is one stored remote Redis TCP endpoint. An empty Password
// means the server has no authentication and no REDISCLI_AUTH is set.
type RemoteTarget struct {
	Host     string
	Port     int
	Password string
}

// Options describe one Redis installation. The agent supplies the fixed
// layout paths; tests point them at a fixture. Host/Port/Password or Remote
// select the remote TCP client instead of the local socket.
type Options struct {
	CLI        string
	Socket     string
	SecretPath string
	Executor   Executor
	Host       string
	Port       int
	Password   string
	Remote     bool
}

// Client talks to one local Redis socket or one remote TCP target through the
// packaged CLI.
type Client struct {
	cli        string
	socket     string
	secretPath string
	exec       Executor
	db         int
	remote     *RemoteTarget
}

// SecretPath reports the credential file path this client reads. It returns
// only the path, never the password, and exists so wiring tests can prove the
// shared data slot is used.
func (c *Client) SecretPath() string { return c.secretPath }

// SocketPath reports the Unix socket this client talks to. The panel page shows
// it as read-only connection information; it is never accepted from a request.
func (c *Client) SocketPath() string { return c.socket }

// NewClient performs no I/O: a missing Redis is reported by the first command
// as redis_cli_missing/redis_unavailable.
func NewClient(o Options) *Client {
	c := &Client{
		cli: o.CLI, socket: o.Socket, secretPath: o.SecretPath,
		exec: o.Executor,
	}
	if o.Remote || o.Host != "" {
		c.remote = &RemoteTarget{Host: o.Host, Port: o.Port, Password: o.Password}
		c.socket = ""
		c.secretPath = ""
	}
	return c
}

// NewRemoteClient builds a client bound to a remote TCP target. The local
// socket and secret path are never consulted for it.
func NewRemoteClient(o Options) *Client {
	o.Remote = true
	return NewClient(o)
}

// RemoteClient returns a shallow copy bound to host:port with the caller's
// password, sharing the packaged CLI path and executor of the receiver. The
// local socket and secret path are cleared so remote auth never reads
// redis.pass.
func (c *Client) RemoteClient(host string, port int, password string) *Client {
	copied := *c
	copied.remote = &RemoteTarget{Host: host, Port: port, Password: password}
	copied.socket = ""
	copied.secretPath = ""
	copied.db = 0
	return &copied
}

// Run executes one Redis command. args are passed directly to redis-cli; no
// shell is involved. The password is read from the 0600 file and passed only
// in REDISCLI_AUTH.
func (c *Client) Run(ctx context.Context, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, requestInvalid("Redis 命令为空")
	}
	out, err := c.invoke(ctx, c.commandArgs("--raw", args...))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// runJSON uses redis-cli's structured output. Collection commands use this
// rather than line-oriented --raw output, where a newline in a member could
// silently shift the whole reply.
func (c *Client) runJSON(ctx context.Context, args ...string) ([]byte, error) {
	if len(args) == 0 {
		return nil, requestInvalid("Redis 命令为空")
	}
	out, err := c.invoke(ctx, c.commandArgs("--json", args...))
	if err != nil {
		return nil, err
	}
	return out, nil
}

// BackupTo asks redis-cli to stream a consistent RDB into path. The target is
// the socket or the remote -h/-p endpoint; an RDB snapshot covers every
// database of the instance.
func (c *Client) BackupTo(ctx context.Context, path string) error {
	if strings.TrimSpace(path) == "" {
		return Coded(protocol.CodeRedisBackupFailed, "Redis 备份临时文件为空")
	}
	args := append(c.targetArgs(), "-e", "--no-auth-warning", "--rdb", path)
	_, err := c.invoke(ctx, args)
	return err
}

// targetArgs selects -s for the local instance and -h/-p for a remote target.
func (c *Client) targetArgs() []string {
	if c.remote != nil {
		return []string{"-h", c.remote.Host, "-p", strconv.Itoa(c.remote.Port)}
	}
	return []string{"-s", c.socket}
}

func (c *Client) commandArgs(mode string, args ...string) []string {
	out := c.targetArgs()
	if c.db > 0 {
		out = append(out, "-n", strconv.Itoa(c.db))
	}
	out = append(out, "-e", "--no-auth-warning", mode)
	return append(out, args...)
}

// atDB returns a shallow copy of the client bound to db. The executor is an
// interface value and is safe to share; SecretPath/SocketPath stay identical.
func (c *Client) atDB(db int) *Client {
	copied := *c
	copied.db = db
	return &copied
}

func (c *Client) invoke(ctx context.Context, args []string) ([]byte, error) {
	if err := c.checkCLI(); err != nil {
		return nil, err
	}
	env, secret, err := c.authEnv()
	if err != nil {
		return nil, err
	}
	if c.exec == nil {
		return nil, Coded(protocol.CodeRedisUnavailable, "Redis 执行器未初始化")
	}
	stdout, stderr, runErr := c.exec.Run(ctx, c.cli, args, env)
	if runErr != nil {
		return nil, executeError(ctx, runErr, stderr, secret)
	}
	return stdout, nil
}

// authEnv returns the environment for one remote-cli invocation and the
// secret to redact from stderr. Local clients read redis.pass; remote clients
// use their own password and never touch the file.
func (c *Client) authEnv() ([]string, string, error) {
	if c.remote != nil {
		if c.remote.Password == "" {
			return []string{"LC_ALL=C"}, "", nil
		}
		return []string{"REDISCLI_AUTH=" + c.remote.Password, "LC_ALL=C"}, c.remote.Password, nil
	}
	secret, err := c.readSecret()
	if err != nil {
		return nil, "", err
	}
	return []string{"REDISCLI_AUTH=" + secret, "LC_ALL=C"}, secret, nil
}

func (c *Client) checkCLI() error {
	info, err := os.Lstat(c.cli)
	if err != nil || !cliModeUsable(info.Mode()) || info.Mode()&os.ModeSymlink != 0 {
		return Coded(protocol.CodeRedisCLIMissing,
			"未找到 Redis 包内的 redis-cli（apps/redis/current/sbin/redis-cli）")
	}
	return nil
}

func (c *Client) readSecret() (string, error) {
	info, err := os.Lstat(c.secretPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", Coded(protocol.CodeRedisUnavailable,
			"Redis 密码文件不可用（data/redis/redis.pass）")
	}
	if !secretPermissionsSafe(info.Mode()) {
		return "", Coded(protocol.CodeRedisUnavailable,
			"Redis 密码文件权限过宽（要求 0600）")
	}
	raw, err := os.ReadFile(c.secretPath)
	if err != nil {
		return "", Coded(protocol.CodeRedisUnavailable, "无法读取 Redis 密码文件")
	}
	secret := strings.TrimRight(string(raw), "\r\n")
	if secret == "" || strings.IndexByte(secret, 0) >= 0 {
		return "", Coded(protocol.CodeRedisUnavailable, "Redis 密码文件内容无效")
	}
	return secret, nil
}

func executeError(ctx context.Context, runErr error, stderr []byte, secret string) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Coded(protocol.CodeRedisTimeout, "Redis 操作超时")
	}
	msg := safeText(string(stderr))
	if secret != "" {
		msg = safeText(strings.ReplaceAll(string(stderr), secret, "***"))
	}
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "noauth"),
		strings.Contains(lower, "wrongpass"),
		strings.Contains(lower, "authentication required"),
		strings.Contains(lower, "invalid password"):
		return Coded(protocol.CodeRedisAuthFailed, "Redis 认证失败，请检查 redis.pass")
	case strings.Contains(lower, "connection refused"),
		strings.Contains(lower, "could not connect"),
		strings.Contains(lower, "connection reset"),
		strings.Contains(lower, "no such file or directory"),
		strings.Contains(lower, "socket"):
		return Coded(protocol.CodeRedisUnavailable, "Redis 未运行或 socket 不可用")
	case strings.Contains(lower, "unknown command"):
		return Coded(protocol.CodeRedisUnsupported, "当前 Redis 不支持该命令")
	case strings.Contains(lower, "noperm"),
		strings.Contains(lower, "no permissions"):
		return Coded(protocol.CodeRedisUnsupported, "Redis ACL 拒绝该管理命令")
	case strings.Contains(lower, "unknown option"),
		strings.Contains(lower, "unrecognized option"),
		strings.Contains(lower, "unknown argument"):
		return Coded(protocol.CodeRedisUnsupported,
			"当前 redis-cli 不支持 --json；请升级内置 Redis 包")
	case strings.Contains(lower, "permission denied"):
		return Coded(protocol.CodeRedisCLIMissing, "redis-cli 不可执行")
	}
	detail := strings.TrimSpace(msg)
	if len(detail) > 180 {
		detail = detail[:180] + "…"
	}
	if detail == "" {
		detail = "redis-cli 退出失败"
	}
	return Coded(protocol.CodeRedisError, "Redis 命令执行失败："+detail)
}

func safeText(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}
