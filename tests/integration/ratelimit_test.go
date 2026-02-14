//go:build integration

// Package integration provides integration tests for the Sentinel rate limiter.
// These tests require a running Redis instance (provided by testcontainers).
package integration

import (
	"context"
	"log/slog"
	"testing"
	"time"

	redisadapter "github.com/banu-teja/sentinel/internal/adapter/redis"
	"github.com/banu-teja/sentinel/internal/config"
	"github.com/banu-teja/sentinel/internal/domain"
)

// newTestRedisClient creates a Redis client pointing at the given address.
func newTestRedisClient(t *testing.T, addr string) *redisadapter.Client {
	t.Helper()
	logger := slog.Default()
	cfg := config.RedisConfig{
		Addr:         addr,
		PoolSize:     10,
		MinIdleConns: 2,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
		MaxRetries:   3,
	}
	client, err := redisadapter.NewClient(cfg, logger)
	if err != nil {
		t.Fatalf("failed to create Redis client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestSlidingWindowAllow tests that requests within the limit are allowed.
func TestSlidingWindowAllow(t *testing.T) {
	addr := getRedisAddr(t)
	client := newTestRedisClient(t, addr)
	logger := slog.Default()

	limiter := redisadapter.NewSlidingWindowLimiter(client, logger)
	ctx := context.Background()

	policy := domain.Policy{
		Descriptor: "test_allow",
		Limit:      10,
		Window:     time.Minute,
		Strategy:   "sliding_window",
	}

	// First request should be allowed
	req := domain.Request{
		Key:             "user-1",
		Descriptor:      "test_allow",
		TokensRequested: 1,
	}

	decision, err := limiter.Allow(ctx, req, policy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !decision.Allowed {
		t.Error("expected request to be allowed")
	}
	if decision.Remaining != 9 {
		t.Errorf("expected 9 remaining, got %d", decision.Remaining)
	}
	if decision.Reason != domain.ReasonWithinQuota {
		t.Errorf("expected reason WithinQuota, got %s", decision.Reason)
	}
}

// TestSlidingWindowDeny tests that requests exceeding the limit are denied.
func TestSlidingWindowDeny(t *testing.T) {
	addr := getRedisAddr(t)
	client := newTestRedisClient(t, addr)
	logger := slog.Default()

	limiter := redisadapter.NewSlidingWindowLimiter(client, logger)
	ctx := context.Background()

	policy := domain.Policy{
		Descriptor: "test_deny",
		Limit:      5,
		Window:     time.Minute,
		Strategy:   "sliding_window",
	}

	req := domain.Request{
		Key:             "user-deny-test",
		Descriptor:      "test_deny",
		TokensRequested: 1,
	}

	// Use up all tokens
	for i := 0; i < 5; i++ {
		decision, err := limiter.Allow(ctx, req, policy)
		if err != nil {
			t.Fatalf("request %d: unexpected error: %v", i+1, err)
		}
		if !decision.Allowed {
			t.Fatalf("request %d: expected allowed", i+1)
		}
	}

	// Next request should be denied
	decision, err := limiter.Allow(ctx, req, policy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decision.Allowed {
		t.Error("expected request to be denied")
	}
	if decision.Reason != domain.ReasonQuotaExceeded {
		t.Errorf("expected reason QuotaExceeded, got %s", decision.Reason)
	}
}

// TestSlidingWindowMultiToken tests that multi-token requests are handled correctly.
func TestSlidingWindowMultiToken(t *testing.T) {
	addr := getRedisAddr(t)
	client := newTestRedisClient(t, addr)
	logger := slog.Default()

	limiter := redisadapter.NewSlidingWindowLimiter(client, logger)
	ctx := context.Background()

	policy := domain.Policy{
		Descriptor: "test_multi",
		Limit:      10,
		Window:     time.Minute,
		Strategy:   "sliding_window",
	}

	// Request 8 tokens at once
	req := domain.Request{
		Key:             "user-multi",
		Descriptor:      "test_multi",
		TokensRequested: 8,
	}

	decision, err := limiter.Allow(ctx, req, policy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !decision.Allowed {
		t.Error("expected request to be allowed")
	}
	if decision.Remaining != 2 {
		t.Errorf("expected 2 remaining, got %d", decision.Remaining)
	}

	// Request 3 more tokens should be denied (would exceed limit)
	req.TokensRequested = 3
	decision, err = limiter.Allow(ctx, req, policy)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decision.Allowed {
		t.Error("expected request to be denied")
	}
}

// getRedisAddr returns the Redis address for testing.
// Uses REDIS_ADDR env var if set, otherwise defaults to localhost:6379.
func getRedisAddr(t *testing.T) string {
	t.Helper()
	// In CI, you can use testcontainers or a sidecar Redis.
	// For local testing, default to localhost.
	return "localhost:6379"
}
