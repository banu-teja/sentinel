// Package main is the entry point for the Sentinel rate limiter service.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/banu-teja/sentinel/internal/adapter/cache"
	grpcadapter "github.com/banu-teja/sentinel/internal/adapter/grpc"
	redisadapter "github.com/banu-teja/sentinel/internal/adapter/redis"
	"github.com/banu-teja/sentinel/internal/circuitbreaker"
	"github.com/banu-teja/sentinel/internal/config"
	"github.com/banu-teja/sentinel/internal/domain"
	"github.com/banu-teja/sentinel/internal/observability"
	"github.com/banu-teja/sentinel/internal/service"
)

func main() {
	// Parse command-line flags
	configPath := flag.String("config", "configs/sentinel.yaml", "path to configuration file")
	logLevel := flag.String("log-level", "info", "log level (debug, info, warn, error)")
	flag.Parse()

	// Initialize structured logger
	logger := observability.NewLogger(*logLevel)
	slog.SetDefault(logger)

	logger.Info("starting Sentinel rate limiter",
		slog.String("config", *configPath),
	)

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("failed to load configuration", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// Initialize context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initialize OpenTelemetry tracing
	_, shutdownTracer, err := observability.InitTracer(ctx, cfg.Tracing)
	if err != nil {
		logger.Error("failed to initialize tracer", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() {
		if err := shutdownTracer(ctx); err != nil {
			logger.Error("failed to shutdown tracer", slog.String("error", err.Error()))
		}
	}()

	// Initialize Prometheus metrics
	metrics := observability.NewMetrics(cfg.Metrics.Namespace)

	// Initialize Redis client
	redisClient, err := redisadapter.NewClient(cfg.Redis, logger)
	if err != nil {
		logger.Error("failed to create Redis client", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer func() {
		if err := redisClient.Close(); err != nil {
			logger.Error("failed to close Redis client", slog.String("error", err.Error()))
		}
	}()

	// Ping Redis to verify connectivity
	if err := redisClient.Ping(ctx); err != nil {
		logger.Warn("Redis is not available, will fail-open",
			slog.String("error", err.Error()),
		)
	} else {
		logger.Info("Redis connection established",
			slog.String("addr", cfg.Redis.Addr),
		)
	}

	// Initialize sliding window limiter
	limiter := redisadapter.NewSlidingWindowLimiter(redisClient, logger)

	// Initialize local cache
	localCache, err := cache.NewLocalCache(
		cfg.Cache.NumCounters,
		cfg.Cache.MaxCost,
		cfg.Cache.BlockedKeyTTL,
		logger,
	)
	if err != nil {
		logger.Error("failed to create local cache", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer localCache.Close()

	// Initialize circuit breaker
	cbSettings := circuitbreaker.DefaultSettings()
	breaker := circuitbreaker.New(cbSettings, metrics, logger)

	// Initialize config reloads metric to 0
	metrics.ConfigReloadsTotal.WithLabelValues("success").Add(0)

	// Initialize policy store with config watcher for hot-reload
	initialPolicies := configToDomainPolicies(cfg.Policies)
	watcher := config.NewWatcher(*configPath, initialPolicies, logger)
	watcher.OnReload(func(policies []domain.Policy) {
		metrics.ConfigReloadsTotal.WithLabelValues("success").Inc()
		logger.Info("policies reloaded",
			slog.Int("count", len(policies)),
		)
	})

	// Start config watcher in background
	go func() {
		if err := watcher.Watch(ctx); err != nil && err != context.Canceled {
			logger.Error("config watcher error", slog.String("error", err.Error()))
		}
	}()

	// Create rate limit service
	svc := service.NewRateLimitService(
		watcher.PolicyStore,
		limiter,
		localCache,
		breaker,
		metrics,
		logger,
		cfg.Cache.Enabled,
	)

	// Create and start gRPC server
	server, err := grpcadapter.NewServer(cfg.Server, svc, logger)
	if err != nil {
		logger.Error("failed to create gRPC server", slog.String("error", err.Error()))
		os.Exit(1)
	}

	// Handle graceful shutdown
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		sig := <-sigCh
		logger.Info("received shutdown signal", slog.String("signal", sig.String()))
		cancel()
		server.GracefulStop()
	}()

	// Start serving
	if err := server.Serve(); err != nil {
		logger.Error("server error", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

// configToDomainPolicies converts config policies to domain policies.
func configToDomainPolicies(configs []config.PolicyConfig) []domain.Policy {
	policies := make([]domain.Policy, len(configs))
	for i, c := range configs {
		policies[i] = domain.Policy{
			Descriptor: c.Descriptor,
			Limit:      c.Limit,
			Window:     c.Window,
			Strategy:   c.Strategy,
		}
	}
	return policies
}
