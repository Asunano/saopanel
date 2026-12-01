package redisctl

import (
	"context"
	"strconv"

	"saopanel/pkg/protocol"
)

// Delete removes exactly one key after requiring confirm == key. There is no
// command parameter here: the only mutating Redis command this package can run
// on a key is DEL.
func (c *Client) Delete(ctx context.Context, key, confirm string) (protocol.RedisDeleteResult, error) {
	var result protocol.RedisDeleteResult
	normalized, err := NormalizeKey(key)
	if err != nil {
		return result, err
	}
	if confirm != normalized {
		return result, Coded(protocol.CodeRedisConfirmInvalid, "confirm 必须与 key 完全一致")
	}
	raw, err := c.Run(ctx, "DEL", normalized)
	if err != nil {
		return result, err
	}
	count, err := strconv.ParseInt(scalar(raw), 10, 64)
	if err != nil || count < 0 || count > 1 {
		return result, Coded(protocol.CodeRedisError, "Redis DEL 返回值无效")
	}
	result.Deleted = count == 1
	return result, nil
}
