package agentcore

import (
	"context"

	"saopanel/pkg/protocol"
)

// Redis key mutations: the local backend delegates to redisctl after the conn
// seam. Validation already ran at the HTTP edge; redisctl validates again so a
// direct caller cannot bypass the limits.

func (r *agentRedis) Create(ctx context.Context, db int, conn string,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	var result protocol.RedisKeyWriteResult
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	return client.Create(ctx, db, req)
}

func (r *agentRedis) Update(ctx context.Context, db int, conn string,
	req protocol.RedisKeyWriteRequest) (protocol.RedisKeyWriteResult, error) {
	var result protocol.RedisKeyWriteResult
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	return client.Update(ctx, db, req)
}

func (r *agentRedis) DeleteKeys(ctx context.Context, db int, conn string,
	req protocol.RedisDeleteKeysRequest) (protocol.RedisDeleteResult, error) {
	var result protocol.RedisDeleteResult
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	return client.DeleteKeys(ctx, db, req)
}

func (r *agentRedis) Expire(ctx context.Context, db int, conn string,
	req protocol.RedisExpireRequest) (protocol.RedisExpireResult, error) {
	var result protocol.RedisExpireResult
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	return client.Expire(ctx, db, req)
}

func (r *agentRedis) Flush(ctx context.Context, db int, conn, confirm string) (protocol.RedisFlushResult, error) {
	var result protocol.RedisFlushResult
	client, err := r.clientFor(ctx, conn)
	if err != nil {
		return result, err
	}
	return client.Flush(ctx, db, confirm)
}
