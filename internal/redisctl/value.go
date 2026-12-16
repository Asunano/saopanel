package redisctl

import (
	"context"
	"strconv"

	"saopanel/pkg/protocol"
)

const (
	stringReadLimit = 65536
	collectionLimit = 100
	streamLimit     = 20
)

// Value reads one key from db 0 with hard response bounds. Every string that
// leaves this function has been made valid UTF-8; malformed bytes become
// U+FFFD instead of breaking JSON or panicking.
func (c *Client) Value(ctx context.Context, key string) (protocol.RedisValue, error) {
	return c.value(ctx, key)
}

// ValueDB reads one key from the selected database. All subcommands run on
// the db-bound client so TYPE/TTL/MEMORY/STRLEN/GETRANGE/HSCAN/... agree.
func (c *Client) ValueDB(ctx context.Context, db int, key string) (protocol.RedisValue, error) {
	if err := validateDB(db); err != nil {
		return protocol.RedisValue{}, err
	}
	return c.atDB(db).value(ctx, key)
}

func (c *Client) value(ctx context.Context, key string) (protocol.RedisValue, error) {
	var out protocol.RedisValue
	key, err := NormalizeKey(key)
	if err != nil {
		return out, err
	}
	kind, err := c.scalarCommand(ctx, "TYPE", key)
	if err != nil {
		return out, err
	}
	if kind == "none" {
		return out, Coded(protocol.CodeRedisKeyNotFound, "Redis key 不存在")
	}
	ttl, err := c.intCommand(ctx, "TTL", key)
	if err != nil {
		return out, err
	}
	memory, err := c.intCommand(ctx, "MEMORY", "USAGE", key)
	if err != nil {
		memory = -1
	}
	out = protocol.RedisValue{Key: key, Type: kind, TTL: ttl, MemoryUsage: memory}
	switch kind {
	case "string":
		err = c.readString(ctx, key, &out)
	case "hash":
		err = c.readHash(ctx, key, &out)
	case "list":
		err = c.readList(ctx, key, &out)
	case "set":
		err = c.readSet(ctx, key, &out)
	case "zset":
		err = c.readZSet(ctx, key, &out)
	case "stream":
		err = c.readStream(ctx, key, &out)
	default:
		return out, Coded(protocol.CodeRedisUnsupported, "暂不支持读取 Redis 类型 "+kind)
	}
	return out, err
}

func (c *Client) readString(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "STRLEN", key)
	if err != nil {
		return err
	}
	raw, err := c.Run(ctx, "GETRANGE", key, "0", strconv.Itoa(stringReadLimit-1))
	if err != nil {
		return err
	}
	value := trimOneNewline(raw)
	out.Length = length
	out.Value = safeText(string(value))
	out.Truncated = length > int64(len(value)) || length > stringReadLimit
	return nil
}

func (c *Client) readHash(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "HLEN", key)
	if err != nil {
		return err
	}
	raw, err := c.runJSON(ctx, "HSCAN", key, "0", "COUNT", "100")
	if err != nil {
		return err
	}
	cursor, items, err := jsonCursorItems(safeJSON(raw))
	if err != nil {
		return err
	}
	limit := minInt(len(items), collectionLimit*2)
	for i := 0; i+1 < limit; i += 2 {
		out.Hash = append(out.Hash, protocol.RedisFieldValue{
			Field: safeText(items[i]), Value: safeText(items[i+1]),
		})
	}
	out.Length = length
	out.Truncated = cursor != "0" || int64(len(out.Hash)) < length ||
		len(items)%2 != 0 || len(items) > limit
	return nil
}

func (c *Client) readList(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "LLEN", key)
	if err != nil {
		return err
	}
	raw, err := c.runJSON(ctx, "LRANGE", key, "0", strconv.Itoa(collectionLimit-1))
	if err != nil {
		return err
	}
	items, err := jsonStringArray(safeJSON(raw))
	if err != nil {
		return err
	}
	if len(items) > collectionLimit {
		items = items[:collectionLimit]
	}
	out.List = make([]string, 0, len(items))
	for _, item := range items {
		out.List = append(out.List, safeText(item))
	}
	out.Length = length
	out.Truncated = length > int64(len(out.List))
	return nil
}

func (c *Client) readSet(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "SCARD", key)
	if err != nil {
		return err
	}
	raw, err := c.runJSON(ctx, "SSCAN", key, "0", "COUNT", "100")
	if err != nil {
		return err
	}
	cursor, items, err := jsonCursorItems(safeJSON(raw))
	if err != nil {
		return err
	}
	if len(items) > collectionLimit {
		items = items[:collectionLimit]
	}
	out.Set = make([]string, 0, len(items))
	for _, item := range items {
		out.Set = append(out.Set, safeText(item))
	}
	out.Length = length
	out.Truncated = cursor != "0" || int64(len(out.Set)) < length
	return nil
}

func (c *Client) readZSet(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "ZCARD", key)
	if err != nil {
		return err
	}
	raw, err := c.runJSON(ctx, "ZRANGE", key, "0", strconv.Itoa(collectionLimit-1), "WITHSCORES")
	if err != nil {
		return err
	}
	members, err := decodeZSet(safeJSON(raw))
	if err != nil {
		return err
	}
	for _, member := range members {
		out.ZSet = append(out.ZSet, protocol.RedisScoredMember{
			Member: safeText(member.Member), Score: safeText(member.Score),
		})
	}
	out.Length = length
	out.Truncated = length > int64(len(out.ZSet))
	return nil
}

func (c *Client) readStream(ctx context.Context, key string, out *protocol.RedisValue) error {
	length, err := c.intCommand(ctx, "XLEN", key)
	if err != nil {
		return err
	}
	out.Length = length
	raw, err := c.runJSON(ctx, "XREVRANGE", key, "+", "-", "COUNT", strconv.Itoa(streamLimit))
	if err != nil {
		return err
	}
	entries, err := decodeStream(safeJSON(raw))
	if err != nil {
		return err
	}
	out.Stream = &protocol.RedisStream{Entries: entries}
	out.Truncated = length > int64(len(entries))
	return nil
}

func (c *Client) scalarCommand(ctx context.Context, args ...string) (string, error) {
	raw, err := c.Run(ctx, args...)
	if err != nil {
		return "", err
	}
	return scalar(raw), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
