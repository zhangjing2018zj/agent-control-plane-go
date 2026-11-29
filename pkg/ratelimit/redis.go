package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrTenantConcurrency = errors.New("tenant concurrency limit reached")
var ErrModelRateLimit = errors.New("model rate limit reached")

type RedisLimiter struct {
	client *redis.Client
	prefix string
}

func NewRedisLimiter(address, password, prefix string) (*RedisLimiter, error) {
	if address == "" {
		return nil, errors.New("Redis address is required")
	}
	if prefix == "" {
		prefix = "agent:limit:"
	}
	client := redis.NewClient(&redis.Options{Addr: address, Password: password})
	if err := client.Ping(context.Background()).Err(); err != nil {
		_ = client.Close()
		return nil, err
	}
	return &RedisLimiter{client: client, prefix: prefix}, nil
}

var acquireRunScript = redis.NewScript(`
local key = KEYS[1]
local now = tonumber(ARGV[1])
local limit = tonumber(ARGV[2])
local run_id = ARGV[3]
local expires = tonumber(ARGV[4])
redis.call('ZREMRANGEBYSCORE', key, '-inf', now)
if redis.call('ZCARD', key) >= limit then
  return 0
end
redis.call('ZADD', key, expires, run_id)
redis.call('PEXPIRE', key, expires - now)
return 1
`)

func (l *RedisLimiter) AcquireRun(
	ctx context.Context,
	tenantID, runID string,
	limit int,
	ttl time.Duration,
) error {
	if limit <= 0 {
		return nil
	}
	now := time.Now().UnixMilli()
	expires := now + ttl.Milliseconds()
	allowed, err := acquireRunScript.Run(
		ctx, l.client, []string{l.prefix + "runs:" + tenantID},
		now, limit, runID, expires,
	).Int()
	if err != nil {
		return err
	}
	if allowed == 0 {
		return ErrTenantConcurrency
	}
	return nil
}

func (l *RedisLimiter) ReleaseRun(ctx context.Context, tenantID, runID string) error {
	return l.client.ZRem(ctx, l.prefix+"runs:"+tenantID, runID).Err()
}

var modelLimitScript = redis.NewScript(`
local current = redis.call('INCR', KEYS[1])
if current == 1 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
if current > tonumber(ARGV[2]) then
  return 0
end
return current
`)

func (l *RedisLimiter) WaitModel(
	ctx context.Context,
	tenantID, model string,
	limit int,
	window time.Duration,
) error {
	if limit <= 0 {
		return nil
	}
	for {
		key := fmt.Sprintf("%smodel:%s:%s:%d", l.prefix, tenantID, model, time.Now().Unix()/60)
		allowed, err := modelLimitScript.Run(
			ctx, l.client, []string{key}, window.Milliseconds(), limit,
		).Int()
		if err != nil {
			return err
		}
		if allowed > 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ErrModelRateLimit
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (l *RedisLimiter) Close() error {
	return l.client.Close()
}
