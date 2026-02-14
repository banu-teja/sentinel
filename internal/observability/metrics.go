// Package observability provides metrics, tracing, and logging for Sentinel.
package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds all Prometheus metrics for Sentinel.
type Metrics struct {
	// DecisionsTotal counts rate limit decisions by status and descriptor.
	DecisionsTotal *prometheus.CounterVec

	// LatencySeconds tracks rate limit check latency.
	LatencySeconds *prometheus.HistogramVec

	// RedisOperationDuration tracks Redis operation latency.
	RedisOperationDuration *prometheus.HistogramVec

	// CacheHitsTotal counts local cache hits.
	CacheHitsTotal prometheus.Counter

	// CacheMissesTotal counts local cache misses.
	CacheMissesTotal prometheus.Counter

	// CircuitBreakerState tracks circuit breaker state changes.
	CircuitBreakerState *prometheus.GaugeVec

	// ActiveConnections tracks current Redis connection pool stats.
	ActiveConnections *prometheus.GaugeVec

	// ConfigReloadsTotal counts configuration reload events.
	ConfigReloadsTotal *prometheus.CounterVec
}

// NewMetrics creates and registers all Prometheus metrics.
func NewMetrics(namespace string) *Metrics {
	return &Metrics{
		DecisionsTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "decisions_total",
			Help:      "Total number of rate limit decisions",
		}, []string{"status", "reason", "descriptor"}),

		LatencySeconds: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "decision_latency_seconds",
			Help:      "Rate limit decision latency in seconds",
			Buckets:   []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1},
		}, []string{"descriptor"}),

		RedisOperationDuration: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "redis_operation_duration_seconds",
			Help:      "Redis operation latency in seconds",
			Buckets:   []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.05},
		}, []string{"operation"}),

		CacheHitsTotal: promauto.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "cache_hits_total",
			Help:      "Total number of local cache hits (zero-network-IO decisions)",
		}),

		CacheMissesTotal: promauto.NewCounter(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "cache_misses_total",
			Help:      "Total number of local cache misses",
		}),

		CircuitBreakerState: promauto.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "circuit_breaker_state",
			Help:      "Current circuit breaker state (0=closed, 1=half-open, 2=open)",
		}, []string{"name"}),

		ActiveConnections: promauto.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "redis_connections",
			Help:      "Number of Redis connections",
		}, []string{"state"}),

		ConfigReloadsTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "config_reloads_total",
			Help:      "Total number of configuration reload events",
		}, []string{"status"}),
	}
}
