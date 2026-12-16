package redisctl

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

const (
	// writeChunkEntries bounds one variadic write command so argv stays well
	// below the kernel argument limit while typical collections stay one call.
	writeChunkEntries = 64
	// tempKeyPrefix names the short-lived key an update builds before RENAME.
	tempKeyPrefix = "__saopanel_tmp__:"
)

// Create writes a new key only when it does not already exist. A key that
// exists is a 409 redis_key_exists, never an overwrite.
func (c *Client) Create(ctx context.Context, db int,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	var result protocol.RedisKeyWriteResult
	if err := validateDB(db); err != nil {
		return result, err
	}
	if err := NormalizeKeyWrite(&req); err != nil {
		return result, err
	}
	client := c.atDB(db)
	exists, err := client.keyExists(ctx, req.Key)
	if err != nil {
		return result, err
	}
	if exists {
		return result, Coded(protocol.CodeRedisKeyExists, "Redis key 已存在")
	}
	if err := client.writeKeyContent(ctx, req.Key, req); err != nil {
		return result, err
	}
	if err := client.applyKeyTTL(ctx, req.Key, req.TTLSeconds); err != nil {
		return result, err
	}
	return protocol.RedisKeyWriteResult{
		Key: req.Key, Type: req.Type, TTLSeconds: req.TTLSeconds,
	}, nil
}

// Update replaces the content of an existing key of the same type. Collections
// are built under a random temporary key, given the requested TTL, then renamed
// over the target so a partial write never replaces the live key.
func (c *Client) Update(ctx context.Context, db int,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	var result protocol.RedisKeyWriteResult
	if err := validateDB(db); err != nil {
		return result, err
	}
	if err := NormalizeKeyWrite(&req); err != nil {
		return result, err
	}
	client := c.atDB(db)
	if err := client.checkUpdateType(ctx, req.Key, req.Type); err != nil {
		return result, err
	}
	if req.Type == "string" {
		if err := client.writeKeyContent(ctx, req.Key, req); err != nil {
			return result, err
		}
		if err := client.applyKeyTTL(ctx, req.Key, req.TTLSeconds); err != nil {
			return result, err
		}
		return protocol.RedisKeyWriteResult{
			Key: req.Key, Type: req.Type, TTLSeconds: req.TTLSeconds,
		}, nil
	}
	if err := client.replaceCollection(ctx, req); err != nil {
		return result, err
	}
	return protocol.RedisKeyWriteResult{
		Key: req.Key, Type: req.Type, TTLSeconds: req.TTLSeconds,
	}, nil
}

func (c *Client) checkUpdateType(ctx context.Context, key, want string) error {
	kind, err := c.keyType(ctx, key)
	if err != nil {
		return err
	}
	if kind == "none" {
		return Coded(protocol.CodeRedisKeyNotFound, "Redis key 不存在")
	}
	if kind == "stream" {
		return Coded(protocol.CodeRedisUnsupported, "暂不支持编辑 stream 类型")
	}
	if kind != want {
		return Coded(protocol.CodeRedisTypeMismatch, "Redis key 类型与请求类型不一致")
	}
	return nil
}

func (c *Client) replaceCollection(ctx context.Context, req protocol.RedisKeyWriteRequest) error {
	temp, err := newTempKey()
	if err != nil {
		return Coded(protocol.CodeRedisError, "无法生成 Redis 临时 key")
	}
	if err := c.writeCollectionTemp(ctx, temp, req); err != nil {
		c.cleanupTemp(temp)
		return err
	}
	if _, err := c.Run(ctx, "RENAME", temp, req.Key); err != nil {
		c.cleanupTemp(temp)
		return err
	}
	return nil
}

func (c *Client) writeCollectionTemp(ctx context.Context, temp string,
	req protocol.RedisKeyWriteRequest) error {
	if err := c.writeKeyContent(ctx, temp, req); err != nil {
		return err
	}
	return c.applyKeyTTL(ctx, temp, req.TTLSeconds)
}

func (c *Client) cleanupTemp(temp string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = c.Run(ctx, "DEL", temp)
}

func newTempKey() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return tempKeyPrefix + hex.EncodeToString(raw), nil
}

// DeleteKeys removes 1..100 keys in one DEL command and reports how many were
// actually deleted.
func (c *Client) DeleteKeys(ctx context.Context, db int,
	req protocol.RedisDeleteKeysRequest) (protocol.RedisDeleteResult, error) {
	var result protocol.RedisDeleteResult
	if err := validateDB(db); err != nil {
		return result, err
	}
	if err := NormalizeDeleteKeys(&req); err != nil {
		return result, err
	}
	args := append([]string{"DEL"}, req.Keys...)
	raw, err := c.atDB(db).Run(ctx, args...)
	if err != nil {
		return result, err
	}
	count, err := parseCountReply(raw, "DEL")
	if err != nil {
		return result, err
	}
	if count < 0 || count > int64(len(req.Keys)) {
		return result, Coded(protocol.CodeRedisError, "Redis DEL 返回值无效")
	}
	result.Deleted = int(count)
	result.Missing = len(req.Keys) - int(count)
	return result, nil
}

// Expire sets or removes the TTL of 1..100 keys. TTL 0 means PERSIST; a
// positive value is EXPIRE seconds.
func (c *Client) Expire(ctx context.Context, db int,
	req protocol.RedisExpireRequest) (protocol.RedisExpireResult, error) {
	var result protocol.RedisExpireResult
	if err := validateDB(db); err != nil {
		return result, err
	}
	if err := NormalizeExpire(&req); err != nil {
		return result, err
	}
	client := c.atDB(db)
	for _, key := range req.Keys {
		exists, err := client.keyExists(ctx, key)
		if err != nil {
			return result, err
		}
		if !exists {
			result.Missing++
			continue
		}
		command := "PERSIST"
		args := []string{command, key}
		if req.TTLSeconds > 0 {
			command = "EXPIRE"
			args = []string{command, key, strconv.FormatInt(req.TTLSeconds, 10)}
		}
		if _, err := client.Run(ctx, args...); err != nil {
			return result, err
		}
		result.Updated++
	}
	return result, nil
}

// Flush removes every key of the selected database. FLUSHALL is deliberately
// not reachable from this package.
func (c *Client) Flush(ctx context.Context, db int, confirm string) (protocol.RedisFlushResult, error) {
	var result protocol.RedisFlushResult
	if err := validateDB(db); err != nil {
		return result, err
	}
	if err := NormalizeFlushConfirm(confirm); err != nil {
		return result, err
	}
	if _, err := c.atDB(db).Run(ctx, "FLUSHDB"); err != nil {
		return result, err
	}
	return protocol.RedisFlushResult{Flushed: true, DB: db}, nil
}

func (c *Client) keyExists(ctx context.Context, key string) (bool, error) {
	raw, err := c.Run(ctx, "EXISTS", key)
	if err != nil {
		return false, err
	}
	count, err := parseCountReply(raw, "EXISTS")
	if err != nil {
		return false, err
	}
	if count < 0 {
		return false, Coded(protocol.CodeRedisError, "Redis EXISTS 返回值无效")
	}
	return count > 0, nil
}

func (c *Client) keyType(ctx context.Context, key string) (string, error) {
	raw, err := c.Run(ctx, "TYPE", key)
	if err != nil {
		return "", err
	}
	return scalar(raw), nil
}

func parseCountReply(raw []byte, command string) (int64, error) {
	count, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, Coded(protocol.CodeRedisError, "Redis "+command+" 返回值无效")
	}
	return count, nil
}

func (c *Client) applyKeyTTL(ctx context.Context, key string, ttl int64) error {
	if ttl <= 0 {
		return nil
	}
	_, err := c.Run(ctx, "EXPIRE", key, strconv.FormatInt(ttl, 10))
	return err
}

func (c *Client) writeKeyContent(ctx context.Context, key string,
	req protocol.RedisKeyWriteRequest) error {
	switch req.Type {
	case "string":
		_, err := c.Run(ctx, "SET", key, *req.Value)
		return err
	case "hash":
		return c.writeHash(ctx, key, *req.Hash)
	case "list":
		return c.writeStringChunks(ctx, "RPUSH", key, *req.List)
	case "set":
		return c.writeStringChunks(ctx, "SADD", key, *req.Set)
	default:
		return c.writeZSet(ctx, key, *req.ZSet)
	}
}

func (c *Client) writeHash(ctx context.Context, key string, entries []protocol.RedisFieldValue) error {
	for start := 0; start < len(entries); start += writeChunkEntries {
		end := minInt(start+writeChunkEntries, len(entries))
		args := make([]string, 0, 2+2*(end-start))
		args = append(args, "HSET", key)
		for _, entry := range entries[start:end] {
			args = append(args, entry.Field, entry.Value)
		}
		if _, err := c.Run(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) writeStringChunks(ctx context.Context, command, key string, items []string) error {
	for start := 0; start < len(items); start += writeChunkEntries {
		end := minInt(start+writeChunkEntries, len(items))
		args := make([]string, 0, 2+end-start)
		args = append(args, command, key)
		args = append(args, items[start:end]...)
		if _, err := c.Run(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) writeZSet(ctx context.Context, key string, entries []protocol.RedisScoredMember) error {
	for start := 0; start < len(entries); start += writeChunkEntries {
		end := minInt(start+writeChunkEntries, len(entries))
		args := make([]string, 0, 2+2*(end-start))
		args = append(args, "ZADD", key)
		for _, entry := range entries[start:end] {
			args = append(args, entry.Score, entry.Member)
		}
		if _, err := c.Run(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}
