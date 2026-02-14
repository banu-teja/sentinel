package redis

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"time"

	goredis "github.com/redis/go-redis/v9"

	"github.com/banu-teja/sentinel/internal/domain"
)

//go:embed scripts/sliding_window.lua
var slidingWindowScript string

// SlidingWindowLimiter implements domain.RateLimiter using a Redis-backed
// sliding window counter with an embedded Lua script for atomicity.
type SlidingWindowLimiter struct {
	client    *Client
	script    *goredis.Script
	logger    *slog.Logger
}

// NewSlidingWindowLimiter creates a new Redis-backed sliding window rate limiter.
// It pre-loads the Lua script into Redis for efficient execution via EVALSHA.
func NewSlidingWindowLimiter(client *Client, logger *slog.Logger) *SlidingWindowLimiter {
	script := goredis.NewScript(slidingWindowScript)

	return &SlidingWindowLimiter{
		client: client,
		script: script,
		logger: logger,
	}
}

// Allow checks whether the request should be allowed based on the sliding window algorithm.
// The Lua script runs atomically on the Redis server to prevent race conditions.
func (s *SlidingWindowLimiter) Allow(ctx context.Context, req domain.Request, policy domain.Policy) (domain.Decision, error) {
	now := time.Now()
	nowMs := now.UnixMilli()
	windowMs := policy.Window.Milliseconds()

	tokens := req.TokensRequested
	if tokens <= 0 {
		tokens = 1
	}

	// Execute the Lua script atomically on Redis
	// KEYS[1] = rate limit key
	// ARGV[1] = limit, ARGV[2] = window_ms, ARGV[3] = now_ms, ARGV[4] = tokens
	result, err := s.script.Run(ctx, s.client.Underlying(),
		[]string{req.CacheKey()},
		policy.Limit,
		windowMs,
		nowMs,
		tokens,
	).Int64Slice()

	if err != nil {
		return domain.Decision{}, fmt.Errorf("redis sliding window script failed: %w", err)
	}

	if len(result) != 3 {
		return domain.Decision{}, fmt.Errorf("unexpected script result length: %d", len(result))
	}

	allowed := result[0] == 1
	remaining := result[1]
	resetTimeMs := result[2]

	decision := domain.Decision{
		Allowed:   allowed,
		Remaining: remaining,
		Limit:     policy.Limit,
		ResetAt:   time.UnixMilli(resetTimeMs),
	}

	if allowed {
		decision.Reason = domain.ReasonWithinQuota
	} else {
		decision.Reason = domain.ReasonQuotaExceeded
		decision.RetryAfter = time.Until(time.UnixMilli(resetTimeMs))
		if decision.RetryAfter < 0 {
			decision.RetryAfter = 0
		}
	}

	return decision, nil
}
