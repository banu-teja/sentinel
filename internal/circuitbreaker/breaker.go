// Package circuitbreaker provides a circuit breaker wrapper for the Redis rate limiter.
package circuitbreaker

import (
	"context"
	"log/slog"
	"time"

	"github.com/sony/gobreaker/v2"

	"github.com/banu-teja/sentinel/internal/domain"
	"github.com/banu-teja/sentinel/internal/observability"
)

// Breaker wraps a RateLimiter with circuit breaker functionality.
// When the circuit is open (Redis is unhealthy), it fails open — allowing all traffic.
type Breaker struct {
	cb      *gobreaker.CircuitBreaker[domain.Decision]
	metrics *observability.Metrics
	logger  *slog.Logger
}

// Settings defines circuit breaker configuration.
type Settings struct {
	// Name is the circuit breaker name (for metrics/logging).
	Name string

	// MaxRequests is the maximum number of requests allowed in half-open state.
	MaxRequests uint32

	// Interval is the cyclic period of the closed state to clear internal counts.
	Interval time.Duration

	// Timeout is how long the circuit stays open before transitioning to half-open.
	Timeout time.Duration

	// FailureThreshold is the number of consecutive failures to trip the circuit.
	FailureThreshold uint32

	// FailureRatio is the minimum failure ratio to trip the circuit (0.0 to 1.0).
	FailureRatio float64
}

// DefaultSettings returns production-grade circuit breaker settings.
func DefaultSettings() Settings {
	return Settings{
		Name:             "redis-rate-limiter",
		MaxRequests:      5,
		Interval:         30 * time.Second,
		Timeout:          10 * time.Second,
		FailureThreshold: 5,
		FailureRatio:     0.1,
	}
}

// New creates a new circuit breaker for the rate limiter.
func New(settings Settings, metrics *observability.Metrics, logger *slog.Logger) *Breaker {
	// Initialize metric to 0 (Closed)
	metrics.CircuitBreakerState.WithLabelValues(settings.Name).Set(0)

	cb := gobreaker.NewCircuitBreaker[domain.Decision](gobreaker.Settings{
		Name:        settings.Name,
		MaxRequests: settings.MaxRequests,
		Interval:    settings.Interval,
		Timeout:     settings.Timeout,
		ReadyToTrip: func(counts gobreaker.Counts) bool {
			// Trip if we hit consecutive failures or exceed failure ratio
			if counts.ConsecutiveFailures >= settings.FailureThreshold {
				return true
			}
			if counts.Requests > 10 {
				failureRatio := float64(counts.TotalFailures) / float64(counts.Requests)
				return failureRatio >= settings.FailureRatio
			}
			return false
		},
		OnStateChange: func(name string, from, to gobreaker.State) {
			logger.Warn("circuit breaker state change",
				slog.String("name", name),
				slog.String("from", from.String()),
				slog.String("to", to.String()),
			)

			// Map state to metric value
			// Closed=0, HalfOpen=1, Open=2
			var stateVal float64
			switch to {
			case gobreaker.StateClosed:
				stateVal = 0
			case gobreaker.StateHalfOpen:
				stateVal = 1
			case gobreaker.StateOpen:
				stateVal = 2
			}
			metrics.CircuitBreakerState.WithLabelValues(name).Set(stateVal)
		},
	})

	return &Breaker{
		cb:      cb,
		metrics: metrics,
		logger:  logger,
	}
}

// Execute runs the given function through the circuit breaker.
// If the circuit is open, returns a fail-open decision (allowing traffic).
func (b *Breaker) Execute(ctx context.Context, fn func() (domain.Decision, error)) (domain.Decision, error) {
	decision, err := b.cb.Execute(func() (domain.Decision, error) {
		return fn()
	})

	if err != nil {
		// Circuit breaker is open — fail open (allow traffic)
		b.logger.Warn("circuit breaker open, failing open (allowing traffic)",
			slog.String("error", err.Error()),
		)
		return domain.Decision{
			Allowed: true,
			Reason:  domain.ReasonErrorFailOpen,
		}, nil
	}

	return decision, nil
}

// State returns the current circuit breaker state.
func (b *Breaker) State() gobreaker.State {
	return b.cb.State()
}
