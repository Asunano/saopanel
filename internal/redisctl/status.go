package redisctl

import (
	"context"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

// Status gathers the small INFO subset plus DBSIZE, four CONFIG GET values
// and SLOWLOG LEN. Each CONFIG GET is separate because older Redis versions
// accept only one parameter per call.
func (c *Client) Status(ctx context.Context) (protocol.RedisStatus, error) {
	var status protocol.RedisStatus
	info, err := c.Run(ctx, "INFO")
	if err != nil {
		return status, err
	}
	fields := ParseInfo(info)
	status.Version = fields["redis_version"]
	status.UptimeSeconds = parseInt(fields["uptime_in_seconds"])
	status.ConnectedClients = parseInt(fields["connected_clients"])
	status.UsedMemory = parseInt(fields["used_memory"])
	status.UsedMemoryHuman = fields["used_memory_human"]
	status.MaxMemory = parseInt(fields["maxmemory"])
	status.MaxMemoryPolicy = fields["maxmemory_policy"]
	status.KeyspaceHits = parseInt(fields["keyspace_hits"])
	status.KeyspaceMisses = parseInt(fields["keyspace_misses"])
	status.RDBLastSaveTime = parseInt(fields["rdb_last_save_time"])
	status.AOFEnabled = fields["aof_enabled"] == "1"

	if status.DBSize, err = c.intCommand(ctx, "DBSIZE"); err != nil {
		return status, err
	}
	if status.Config, err = c.config(ctx); err != nil {
		return status, err
	}
	if status.SlowlogLen, err = c.intCommand(ctx, "SLOWLOG", "LEN"); err != nil {
		return status, err
	}
	return status, nil
}

func (c *Client) config(ctx context.Context) (protocol.RedisConfig, error) {
	var cfg protocol.RedisConfig
	keys := []struct {
		name string
		dst  *string
	}{
		{"maxmemory", &cfg.MaxMemory},
		{"maxmemory-policy", &cfg.MaxMemoryPolicy},
		{"appendonly", &cfg.AppendOnly},
		{"save", &cfg.Save},
	}
	for _, key := range keys {
		out, err := c.Run(ctx, "CONFIG", "GET", key.name)
		if err != nil {
			return cfg, err
		}
		value, err := configValue(out, key.name)
		if err != nil {
			return cfg, err
		}
		*key.dst = value
	}
	return cfg, nil
}

// configValue reads the second line of a real `redis-cli --raw CONFIG GET`
// reply: first the requested parameter name, then its value. The value is kept
// verbatim apart from the CLI's trailing newline, because `save` is a list
// (`3600 1 300 100`) and an empty value is legitimate.
func configValue(raw []byte, name string) (string, error) {
	lines := splitRawLines(raw)
	if len(lines) < 2 {
		return "", Coded(protocol.CodeRedisError, "Redis CONFIG GET 返回格式无效")
	}
	for i := 0; i+1 < len(lines); i += 2 {
		if strings.TrimSuffix(lines[i], "\r") == name {
			return strings.TrimSuffix(lines[i+1], "\r"), nil
		}
	}
	return strings.TrimSuffix(lines[1], "\r"), nil
}

func (c *Client) intCommand(ctx context.Context, args ...string) (int64, error) {
	out, err := c.Run(ctx, args...)
	if err != nil {
		return 0, err
	}
	return parseInt(scalar(out)), nil
}

// ParseInfo turns INFO's key:value lines into a map. Comment lines and fields
// without a colon are skipped; a later duplicate wins, matching Redis.
func ParseInfo(raw []byte) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		out[key] = value
	}
	return out
}

func parseInt(raw string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func scalar(raw []byte) string {
	return strings.TrimSpace(string(trimOneNewline(raw)))
}
