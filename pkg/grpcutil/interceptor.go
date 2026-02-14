// Package grpcutil provides a client-side gRPC interceptor for rate limiting.
package grpcutil

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	ratelimitv1 "github.com/banu-teja/sentinel/gen/go/v1"
)

// InterceptorMode defines how the rate limiter interceptor behaves.
type InterceptorMode int

const (
	// ModeStrict blocks requests that exceed the rate limit.
	ModeStrict InterceptorMode = iota
	// ModeAdvisory logs rate limit violations but allows the request to proceed.
	ModeAdvisory
)

// InterceptorConfig configures the rate limit client interceptor.
type InterceptorConfig struct {
	// Mode controls whether to block or log-only on rate limit exceeded.
	Mode InterceptorMode

	// Descriptor is the rate limit descriptor for requests through this interceptor.
	Descriptor string

	// TokensPerRequest is the cost of each request (default: 1).
	TokensPerRequest int64

	// Timeout is the deadline for the rate limit check RPC (default: 5ms).
	Timeout time.Duration

	// Logger for advisory mode logging.
	Logger *slog.Logger
}

// DefaultConfig returns a sensible default interceptor configuration.
func DefaultConfig(descriptor string) InterceptorConfig {
	return InterceptorConfig{
		Mode:             ModeStrict,
		Descriptor:       descriptor,
		TokensPerRequest: 1,
		Timeout:          5 * time.Millisecond,
		Logger:           slog.Default(),
	}
}

// NewUnaryClientInterceptor creates a gRPC unary client interceptor that
// checks rate limits before forwarding requests.
// If Sentinel is unavailable, it fails open (allows the request).
func NewUnaryClientInterceptor(
	sentinelClient ratelimitv1.RateLimitServiceClient,
	cfg InterceptorConfig,
) grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply interface{},
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		// Extract key from metadata or use method as fallback
		key := extractKey(ctx, method)

		// Create rate limit check with short timeout
		checkCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
		defer cancel()

		resp, err := sentinelClient.ShouldAllow(checkCtx, &ratelimitv1.ShouldAllowRequest{
			Key:             key,
			Descriptor_:     cfg.Descriptor,
			TokensRequested: cfg.TokensPerRequest,
		})

		if err != nil {
			// Fail-open: if Sentinel is unavailable, allow the request
			cfg.Logger.Warn("rate limit check failed, failing open",
				slog.String("method", method),
				slog.String("error", err.Error()),
			)
			return invoker(ctx, method, req, reply, cc, opts...)
		}

		if !resp.Allowed {
			if cfg.Mode == ModeAdvisory {
				cfg.Logger.Warn("rate limit exceeded (advisory mode, allowing)",
					slog.String("method", method),
					slog.String("key", key),
					slog.Int64("remaining", resp.RemainingTokens),
				)
				return invoker(ctx, method, req, reply, cc, opts...)
			}

			return status.Errorf(codes.ResourceExhausted,
				"rate limit exceeded: %d remaining, resets at %d",
				resp.RemainingTokens, resp.ResetTimeMs)
		}

		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// extractKey tries to get a rate limit key from gRPC metadata.
// Falls back to the method name if no key is found.
func extractKey(ctx context.Context, method string) string {
	md, ok := metadata.FromOutgoingContext(ctx)
	if ok {
		// Check for common key headers
		if vals := md.Get("x-rate-limit-key"); len(vals) > 0 {
			return vals[0]
		}
		if vals := md.Get("x-forwarded-for"); len(vals) > 0 {
			return vals[0]
		}
		if vals := md.Get("x-user-id"); len(vals) > 0 {
			return vals[0]
		}
	}
	return method
}
