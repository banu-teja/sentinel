// Package domain defines the core business logic interfaces and types
// for the Sentinel rate limiter. This package has ZERO external dependencies.
package domain

import (
	"context"
	"fmt"
	"time"
)

// RateLimiter is the core interface for checking rate limits.
// Implementations may use Redis, local cache, or any other backing store.
type RateLimiter interface {
	// Allow checks whether a request should be allowed based on the configured policy.
	// It returns a Decision indicating the result and any error encountered.
	Allow(ctx context.Context, req Request) (Decision, error)
}

// Request represents a rate limit check request.
type Request struct {
	// Key is the unique identifier for the entity being rate limited
	// (e.g., IP address, user ID, API key).
	Key string

	// Descriptor identifies the resource/endpoint being accessed
	// (e.g., "/api/v1/payment", "login_service").
	Descriptor string

	// TokensRequested is the cost of this request (default: 1).
	// Heavy endpoints can consume more tokens.
	TokensRequested int64

	// Metadata contains optional additional context.
	Metadata map[string]string
}

// Validate validates the rate limit request.
func (r Request) Validate() error {
	if r.Key == "" {
		return fmt.Errorf("key is required")
	}
	if r.Descriptor == "" {
		return fmt.Errorf("descriptor is required")
	}
	if r.TokensRequested <= 0 {
		r.TokensRequested = 1
	}
	return nil
}

// CacheKey returns a composite key for caching and Redis lookups.
func (r Request) CacheKey() string {
	return fmt.Sprintf("rl:{%s}:{%s}", r.Descriptor, r.Key)
}

// Decision contains the result of a rate limit check.
type Decision struct {
	// Allowed indicates whether the request should proceed.
	Allowed bool

	// Remaining is the number of tokens left in the current window.
	Remaining int64

	// Limit is the maximum tokens allowed in the window.
	Limit int64

	// ResetAt is when the current window expires.
	ResetAt time.Time

	// RetryAfter is the suggested duration to wait before retrying (only set when denied).
	RetryAfter time.Duration

	// Reason explains the decision.
	Reason DecisionReason
}

// DecisionReason categorizes why a decision was made.
type DecisionReason int

const (
	// ReasonUnspecified is the default/unknown reason.
	ReasonUnspecified DecisionReason = iota
	// ReasonWithinQuota means the request is within limits.
	ReasonWithinQuota
	// ReasonQuotaExceeded means the request was denied due to quota.
	ReasonQuotaExceeded
	// ReasonCacheHitBlocked means the request was blocked from local cache.
	ReasonCacheHitBlocked
	// ReasonErrorFailOpen means a backend error occurred but traffic is allowed (fail-open).
	ReasonErrorFailOpen
	// ReasonNoPolicy means no rate limit policy was found for the descriptor.
	ReasonNoPolicy
)

// String returns a human-readable representation of the decision reason.
func (r DecisionReason) String() string {
	switch r {
	case ReasonWithinQuota:
		return "within_quota"
	case ReasonQuotaExceeded:
		return "quota_exceeded"
	case ReasonCacheHitBlocked:
		return "cache_hit_blocked"
	case ReasonErrorFailOpen:
		return "error_fail_open"
	case ReasonNoPolicy:
		return "no_policy"
	default:
		return "unspecified"
	}
}
