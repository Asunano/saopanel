package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// RedisTool is the one fixed agent tool for reading Redis. The panel sends an
// action and a few bounded values; it never sends a shell line, argv, path,
// password or arbitrary Redis command.
//
// The legacy tool is read-only: status, scan and value remain; the key and
// backup management of the v1 HTTP surface is not an action of this tool.
const RedisTool = "redis.manage"

// Redis read actions. There is no write action: the panel page is an overall
// status plus a key browser, and writes travel through the v1 HTTP routes.
const (
	RedisActionStatus = "status"
	RedisActionScan   = "scan"
	RedisActionValue  = "value"
)

// Redis error codes cross the panel/agent link and are returned verbatim by
// the HTTP layer so the page can distinguish "not installed" from "wrong key".
const (
	CodeRedisUnavailable        = "redis_unavailable"
	CodeRedisAuthFailed         = "redis_auth_failed"
	CodeRedisCLIMissing         = "redis_cli_missing"
	CodeRedisKeyInvalid         = "redis_key_invalid"
	CodeRedisKeyNotFound        = "redis_key_not_found"
	CodeRedisKeyExists          = "redis_key_exists"
	CodeRedisTypeMismatch       = "redis_type_mismatch"
	CodeRedisUnsupported        = "redis_unsupported"
	CodeRedisRequestInvalid     = "redis_request_invalid"
	CodeRedisConfirmInvalid     = "redis_confirm_invalid"
	CodeRedisBusy               = "redis_busy"
	CodeRedisBackupFailed       = "redis_backup_failed"
	CodeRedisBackupInvalid      = "redis_backup_invalid"
	CodeRedisBackupNotFound     = "redis_backup_not_found"
	CodeRedisConnectionNotFound = "redis_connection_not_found"
	CodeRedisConnectionExists   = "redis_connection_exists"
	CodeRedisConnectionFailed   = "redis_connection_failed"
	CodeRedisTimeout            = "redis_timeout"
	CodeRedisError              = "redis_error"
	CodeRedisAdminRequired      = "redis_admin_required"
)

// RedisManageRequest is the complete legacy tool wire shape. Every field is
// optional in Go so one struct can serve all actions, but
// redisctl.NormalizeManageRequest rejects fields that do not belong to the
// selected action.
type RedisManageRequest struct {
	Action string `json:"action"`
	DB     int    `json:"db,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	Match  string `json:"match,omitempty"`
	Key    string `json:"key,omitempty"`
	Count  int    `json:"count,omitempty"`
}

// RedisDB is one keyspace row parsed from INFO's dbN section.
type RedisDB struct {
	Index   int   `json:"index"`
	Keys    int64 `json:"keys"`
	Expires int64 `json:"expires"`
	AvgTTL  int64 `json:"avg_ttl,omitempty"`
}

// RedisStatus is the parsed INFO/DBSIZE snapshot. Socket is the local unix
// socket path the agent talks to (fixed layout); Port is INFO's tcp_port and is
// 0 when Redis only listens on the socket.
type RedisStatus struct {
	Version          string    `json:"version"`
	Port             int64     `json:"port"`
	Socket           string    `json:"socket"`
	UptimeSeconds    int64     `json:"uptime_seconds"`
	ConnectedClients int64     `json:"connected_clients"`
	UsedMemory       int64     `json:"used_memory"`
	UsedMemoryHuman  string    `json:"used_memory_human"`
	MaxMemory        int64     `json:"maxmemory"`
	MaxMemoryPolicy  string    `json:"maxmemory_policy"`
	KeyspaceHits     int64     `json:"keyspace_hits"`
	KeyspaceMisses   int64     `json:"keyspace_misses"`
	RDBLastSaveTime  int64     `json:"rdb_last_save_time"`
	AOFEnabled       bool      `json:"aof_enabled"`
	DBSize           int64     `json:"dbsize"`
	DBs              []RedisDB `json:"dbs"`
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

// RedisScoredMember is one sorted-set member. The read surface and the write
// request share the shape; the JSON decoder accepts both a numeric score and
// its string spelling because redis-cli emits scores as strings while the panel
// form submits numbers, and it keeps the field a plain string.
type RedisScoredMember struct {
	Member string `json:"member"`
	Score  string `json:"score"`
}

// UnmarshalJSON accepts a string or number score while keeping strict field
// validation for the nested object.
func (m *RedisScoredMember) UnmarshalJSON(data []byte) error {
	var wire struct {
		Member *string         `json:"member"`
		Score  json.RawMessage `json:"score"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("redis scored member has trailing data")
	}
	score, err := decodeRedisScore(wire.Score)
	if err != nil {
		return err
	}
	if wire.Member != nil {
		m.Member = *wire.Member
	}
	m.Score = score
	return nil
}

func decodeRedisScore(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", errors.New("redis score must be a number or string")
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return "", err
		}
		return text, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var num json.Number
	if err := dec.Decode(&num); err != nil {
		return "", errors.New("redis score must be a number or string")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", errors.New("redis score has trailing data")
	}
	return num.String(), nil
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

// RedisKeyWriteRequest is the body of POST/PUT /v1/redis/keys. Exactly one
// type-specific field is present and non-nil; the pointer distinguishes an
// absent field from an empty collection or an empty string value.
type RedisKeyWriteRequest struct {
	Key        string               `json:"key"`
	Type       string               `json:"type"`
	TTLSeconds int64                `json:"ttl_seconds"`
	Value      *string              `json:"value,omitempty"`
	Hash       *[]RedisFieldValue   `json:"hash,omitempty"`
	List       *[]string            `json:"list,omitempty"`
	Set        *[]string            `json:"set,omitempty"`
	ZSet       *[]RedisScoredMember `json:"zset,omitempty"`
}

// RedisKeyWriteResult is the read-back identity of one create or update.
type RedisKeyWriteResult struct {
	Key        string `json:"key"`
	Type       string `json:"type"`
	TTLSeconds int64  `json:"ttl_seconds"`
}

// RedisDeleteKeysRequest is the body of POST /v1/redis/keys/delete.
type RedisDeleteKeysRequest struct {
	Keys    []string `json:"keys"`
	Confirm string   `json:"confirm"`
}

// RedisDeleteResult reports the batch delete outcome: Deleted keys removed and
// Missing requested keys that did not exist.
type RedisDeleteResult struct {
	Deleted int `json:"deleted"`
	Missing int `json:"missing"`
}

// RedisExpireRequest is the body of POST /v1/redis/keys/expire.
type RedisExpireRequest struct {
	Keys       []string `json:"keys"`
	TTLSeconds int64    `json:"ttl_seconds"`
}

// RedisExpireResult reports the batch expiry outcome.
type RedisExpireResult struct {
	Updated int `json:"updated"`
	Missing int `json:"missing"`
}

// RedisFlushRequest is the body of POST /v1/redis/flush.
type RedisFlushRequest struct {
	Confirm string `json:"confirm"`
}

// RedisFlushResult is the flushed database answer.
type RedisFlushResult struct {
	Flushed bool `json:"flushed"`
	DB      int  `json:"db"`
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

// RedisBackupCreateResult wraps one freshly created backup.
type RedisBackupCreateResult struct {
	Backup RedisBackup `json:"backup"`
}

// RedisBackupDeleteResult confirms one backup file was removed.
type RedisBackupDeleteResult struct {
	Deleted bool `json:"deleted"`
}

// RedisConnection is the password-free view of one stored remote Redis TCP
// target. HasPassword reports whether the 0600 state file holds a secret for
// it; the secret itself never crosses the API.
type RedisConnection struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	HasPassword bool   `json:"has_password"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// RedisConnectionResult is the create answer: the same password-free view.
type RedisConnectionResult = RedisConnection

// RedisConnectionInput is the POST /v1/redis/connections body. Password is
// write-only: it is stored in the agent state file and never echoed.
type RedisConnectionInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Password string `json:"password,omitempty"`
}

// RedisConnectionList is the GET /v1/redis/connections answer.
type RedisConnectionList struct {
	Connections []RedisConnection `json:"connections"`
}

// RedisConnectionDeleteResult confirms one stored connection was removed.
type RedisConnectionDeleteResult struct {
	Deleted bool `json:"deleted"`
}
