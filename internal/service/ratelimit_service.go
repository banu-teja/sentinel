// Package service provides the application service layer that orchestrates
// domain logic with adapters (cache, circuit breaker, Redis).
package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/banu-teja/sentinel/internal/adapter/cache"
	redisadapter "github.com/banu-teja/sentinel/internal/adapter/redis"
	"github.com/banu-teja/sentinel/internal/circuitbreaker"
	"github.com/banu-teja/sentinel/internal/domain"
	"github.com/banu-teja/sentinel/internal/observability"
)

// RateLimitService orchestrates the rate limiting flow:
// 1. Look up policy for descriptor
// 2. Check L1 cache for blocked verdict
// 3. Route through circuit breaker to Redis
// 4. Cache blocked verdicts locally
// 5. Emit metrics and traces
type RateLimitService struct {
	policyStore  func() domain.PolicyStore // function to get current policy store (hot-reloadable)
	limiter      *redisadapter.SlidingWindowLimiter
	cache        *cache.LocalCache
	breaker      *circuitbreaker.Breaker
	metrics      *observability.Metrics
	logger       *slog.Logger
	cacheEnabled bool
}

// NewRateLimitService creates a new rate limit service with all dependencies.
func NewRateLimitService(
	policyStoreFn func() domain.PolicyStore,
	limiter *redisadapter.SlidingWindowLimiter,
	localCache *cache.LocalCache,
	breaker *circuitbreaker.Breaker,
	metrics *observability.Metrics,
	logger *slog.Logger,
	cacheEnabled bool,
) *RateLimitService {
	return &RateLimitService{
		policyStore:  policyStoreFn,
		limiter:      limiter,
		cache:        localCache,
		breaker:      breaker,
		metrics:      metrics,
		logger:       logger,
		cacheEnabled: cacheEnabled,
	}
}

// ShouldAllow determines whether a request should be allowed.
func (s *RateLimitService) ShouldAllow(ctx context.Context, req domain.Request) (domain.Decision, error) {
	start := time.Now()
	defer func() {
		s.metrics.LatencySeconds.WithLabelValues(req.Descriptor).Observe(time.Since(start).Seconds())
	}()

	// Validate request
	if err := req.Validate(); err != nil {
		return domain.Decision{}, err
	}

	// Default tokens
	if req.TokensRequested <= 0 {
		req.TokensRequested = 1
	}

	// Step 1: Look up policy
	policy := s.policyStore().GetPolicy(req.Descriptor)
	if policy == nil {
		decision := domain.Decision{
			Allowed: true,
			Reason:  domain.ReasonNoPolicy,
		}
		s.recordDecision(req, decision)
		return decision, nil
	}

	// Step 2: Check L1 cache for blocked verdict (zero network I/O)
	if s.cacheEnabled {
		if entry, blocked := s.cache.Get(req.CacheKey()); blocked {
			s.metrics.CacheHitsTotal.Inc()
			decision := domain.Decision{
				Allowed:    false,
				Remaining:  entry.Remaining,
				Limit:      entry.Limit,
				ResetAt:    entry.ResetAt,
				RetryAfter: time.Until(entry.ResetAt),
				Reason:     domain.ReasonCacheHitBlocked,
			}
			s.recordDecision(req, decision)
			return decision, nil
		}
		s.metrics.CacheMissesTotal.Inc()
	}

	// Step 3: Route through circuit breaker to Redis
	redisStart := time.Now()
	decision, err := s.breaker.Execute(ctx, func() (domain.Decision, error) {
		return s.limiter.Allow(ctx, req, *policy)
	})
	s.metrics.RedisOperationDuration.WithLabelValues("sliding_window").Observe(time.Since(redisStart).Seconds())

	if err != nil {
		// Should not reach here because circuit breaker handles errors,
		// but handle defensively with fail-open.
		s.logger.Error("rate limit check failed",
			slog.String("key", req.Key),
			slog.String("descriptor", req.Descriptor),
			slog.String("error", err.Error()),
		)
		decision = domain.Decision{
			Allowed: true,
			Reason:  domain.ReasonErrorFailOpen,
		}
	}

	// Step 4: Cache blocked verdicts locally
	if s.cacheEnabled && !decision.Allowed && decision.Reason == domain.ReasonQuotaExceeded {
		s.cache.SetBlocked(req.CacheKey(), &cache.BlockedEntry{
			Remaining: decision.Remaining,
			Limit:     decision.Limit,
			ResetAt:   decision.ResetAt,
		})
	}

	s.recordDecision(req, decision)
	return decision, nil
}

// recordDecision records a rate limit decision in metrics.
func (s *RateLimitService) recordDecision(req domain.Request, decision domain.Decision) {
	status := "allowed"
	if !decision.Allowed {
		status = "denied"
	}
	s.metrics.DecisionsTotal.WithLabelValues(status, decision.Reason.String(), req.Descriptor).Inc()
}
