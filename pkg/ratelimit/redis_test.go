package ratelimit

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisLimiter(t *testing.T) {
	server := miniredis.RunT(t)
	limiter, err := NewRedisLimiter(server.Addr(), "", "test:")
	if err != nil {
		t.Fatal(err)
	}
	defer limiter.Close()
	ctx := context.Background()
	if err := limiter.AcquireRun(ctx, "tenant", "run-1", 1, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := limiter.AcquireRun(ctx, "tenant", "run-2", 1, time.Minute); !errors.Is(err, ErrTenantConcurrency) {
		t.Fatalf("error = %v", err)
	}
	if err := limiter.ReleaseRun(ctx, "tenant", "run-1"); err != nil {
		t.Fatal(err)
	}
	if err := limiter.AcquireRun(ctx, "tenant", "run-2", 1, time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestModelRateLimit(t *testing.T) {
	server := miniredis.RunT(t)
	limiter, err := NewRedisLimiter(server.Addr(), "", "test:")
	if err != nil {
		t.Fatal(err)
	}
	defer limiter.Close()
	ctx := context.Background()
	if err := limiter.WaitModel(ctx, "tenant", "model", 1, time.Minute); err != nil {
		t.Fatal(err)
	}
	blocked, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if err := limiter.WaitModel(blocked, "tenant", "model", 1, time.Minute); !errors.Is(err, ErrModelRateLimit) {
		t.Fatalf("error = %v", err)
	}
}
