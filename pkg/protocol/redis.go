package protocol

import "time"

// RedisTool is the one fixed agent tool for Redis management. The panel sends
// an action and a few bounded values; it never sends a shell line, argv, path,
// password or arbitrary Redis command.
const RedisTool = "redis.manage"

// Redis management actions.
const (
	RedisActionStatus      = "status"
	RedisActionScan        = "scan"
	RedisActionValue       = "value"
	RedisActionDelete      = "delete"
	RedisActionBackup      = "backup"
	RedisActionListBackups = "list_backups"
)

// Redis error codes cross the panel/agent link and are returned verbatim by
// the HTTP layer so the page can distinguish "not installed" from "wrong key".
const (
	CodeRedisUnavailable    = "redis_unavailable"
	CodeRedisAuthFailed     = "redis_auth_failed"
	CodeRedisCLIMissing     = "redis_cli_missing"
	CodeRedisKeyInvalid     = "redis_key_invalid"
	CodeRedisKeyNotFound    = "redis_key_not_found"
	CodeRedisConfirmInvalid = "redis_confirm_invalid"
	CodeRedisBackupFailed   = "redis_backup_failed"
	CodeRedisBackupInvalid  = "redis_backup_invalid"
	CodeRedisBackupNotFound = "redis_backup_not_found"
	CodeRedisUnsupported    = "redis_unsupported"
	CodeRedisBusy           = "redis_busy"
	CodeRedisRequestInvalid = "redis_request_invalid"
	CodeRedisTimeout        = "redis_timeout"
	CodeRedisError          = "redis_error"
	CodeRedisAdminRequired  = "redis_admin_required"
)

// RedisManageRequest is the complete wire shape. Every field is optional in
// Go so one struct can serve all actions, but redisctl.NormalizeManageRequest
// rejects fields that do not belong to the selected action.
type RedisManageRequest struct {
	Action  string `json:"action"`
	Cursor  string `json:"cursor,omitempty"`
	Match   string `json:"match,omitempty"`
	Key     string `json:"key,omitempty"`
	Confirm string `json:"confirm,omitempty"`
	Count   int    `json:"count,omitempty"`
}

// RedisConfig is the CONFIG GET subset shown on the status card.
type RedisConfig struct {
	MaxMemory       string `json:"maxmemory"`
	MaxMemoryPolicy string `json:"maxmemory_policy"`
	AppendOnly      string `json:"appendonly"`
	Save            string `json:"save"`
}

// RedisStatus is the parsed INFO/DBSIZE/CONFIG/SLOWLOG snapshot.
type RedisStatus struct {
	Version          string      `json:"version"`
	UptimeSeconds    int64       `json:"uptime_seconds"`
	ConnectedClients int64       `json:"connected_clients"`
	UsedMemory       int64       `json:"used_memory"`
	UsedMemoryHuman  string      `json:"used_memory_human"`
	MaxMemory        int64       `json:"maxmemory"`
	MaxMemoryPolicy  string      `json:"maxmemory_policy"`
	KeyspaceHits     int64       `json:"keyspace_hits"`
	KeyspaceMisses   int64       `json:"keyspace_misses"`
	RDBLastSaveTime  int64       `json:"rdb_last_save_time"`
	AOFEnabled       bool        `json:"aof_enabled"`
	DBSize           int64       `json:"dbsize"`
	Config           RedisConfig `json:"config"`
	SlowlogLen       int64       `json:"slowlog_len"`
}

// RedisScanResult is one SCAN page. Skipped counts keys that could not be
// represented safely as UTF-8 or were longer than the UI's key limit.
type RedisScanResult struct {
	Cursor  string   `json:"cursor"`
	Keys    []string `json:"keys"`
	Count   int      `json:"count"`
	Skipped int      `json:"skipped,omitempty"`
}

// RedisFieldValue is one hash or stream field.
type RedisFieldValue struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// RedisScoredMember is one sorted-set member.
type RedisScoredMember struct {
	Member string `json:"member"`
	Score  string `json:"score"`
}

// RedisStreamEntry is one stream record. Entries are returned newest first,
// matching XREVRANGE.
type RedisStreamEntry struct {
	ID     string            `json:"id"`
	Fields []RedisFieldValue `json:"fields"`
}

// RedisStream is the bounded stream view: total length plus the last 20
// entries when the server accepts XREVRANGE.
type RedisStream struct {
	Entries []RedisStreamEntry `json:"entries,omitempty"`
}

// RedisValue is a bounded key detail. Exactly one of Value/Hash/List/Set/ZSet/
// Stream matches Type; the rest are omitted.
type RedisValue struct {
	Key         string              `json:"key"`
	Type        string              `json:"type"`
	TTL         int64               `json:"ttl"`
	MemoryUsage int64               `json:"memory_usage"`
	Length      int64               `json:"length"`
	Value       string              `json:"value,omitempty"`
	Hash        []RedisFieldValue   `json:"hash,omitempty"`
	List        []string            `json:"list,omitempty"`
	Set         []string            `json:"set,omitempty"`
	ZSet        []RedisScoredMember `json:"zset,omitempty"`
	Stream      *RedisStream        `json:"stream,omitempty"`
	Truncated   bool                `json:"truncated"`
}

// RedisDeleteResult reports whether the single DEL removed a key. The API
// never echoes the key in the response or the audit event.
type RedisDeleteResult struct {
	Deleted bool `json:"deleted"`
}

// RedisBackup is one retained RDB artifact.
type RedisBackup struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// RedisBackupList is the local backup directory listing.
type RedisBackupList struct {
	Backups []RedisBackup `json:"backups"`
	Count   int           `json:"count"`
}
