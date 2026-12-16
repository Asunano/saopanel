package redisctl

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"saopanel/pkg/protocol"
)

// Status gathers the INFO subset the overview needs plus DBSIZE. It runs no
// CONFIG or SLOWLOG command: the page reports the program, not its settings —
// configuration stays in redis.conf / redis-cli.
func (c *Client) Status(ctx context.Context) (protocol.RedisStatus, error) {
	var status protocol.RedisStatus
	info, err := c.Run(ctx, "INFO")
	if err != nil {
		return status, err
	}
	fields := ParseInfo(info)
	status.Version = fields["redis_version"]
	status.Port = parseInt(fields["tcp_port"])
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
	status.DBs = parseKeyspace(fields)

	if status.DBSize, err = c.intCommand(ctx, "DBSIZE"); err != nil {
		return status, err
	}
	return status, nil
}

// parseKeyspace turns INFO's dbN lines into one row per database:
//
//	db0:keys=12,expires=3,avg_ttl=0
//
// The rows are ordered by index so the page shows db0, db1, … rather than the
// map's iteration order. A Redis with no keys has no dbN line at all, which is
// an empty slice, not null.
func parseKeyspace(fields map[string]string) []protocol.RedisDB {
	dbs := make([]protocol.RedisDB, 0, 4)
	for name, value := range fields {
		index, ok := keyspaceIndex(name)
		if !ok {
			continue
		}
		db := protocol.RedisDB{Index: index}
		for _, part := range strings.Split(value, ",") {
			key, raw, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(key) {
			case "keys":
				db.Keys = parseInt(raw)
			case "expires":
				db.Expires = parseInt(raw)
			case "avg_ttl":
				db.AvgTTL = parseInt(raw)
			}
		}
		dbs = append(dbs, db)
	}
	sort.Slice(dbs, func(i, j int) bool { return dbs[i].Index < dbs[j].Index })
	return dbs
}

// keyspaceIndex accepts exactly "db" followed by decimal digits. INFO has one
// such field per non-empty database; any other field name is not a keyspace.
func keyspaceIndex(name string) (int, bool) {
	if !strings.HasPrefix(name, "db") || len(name) == 2 {
		return 0, false
	}
	n, err := strconv.Atoi(name[2:])
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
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
