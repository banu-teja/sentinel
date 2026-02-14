// Package grpc provides the gRPC server adapter for Sentinel.
package grpc

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	ratelimitv1 "github.com/banu-teja/sentinel/gen/go/v1"
	"github.com/banu-teja/sentinel/internal/config"
	"github.com/banu-teja/sentinel/internal/service"
)

// Server wraps the gRPC server with production configuration.
type Server struct {
	grpcServer    *grpc.Server
	healthServer  *health.Server
	metricsServer *http.Server
	listener      net.Listener
	logger        *slog.Logger
	cfg           config.ServerConfig
}

// NewServer creates a new gRPC server with production hardening.
func NewServer(
	cfg config.ServerConfig,
	svc *service.RateLimitService,
	logger *slog.Logger,
) (*Server, error) {
	// Production gRPC server options
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(cfg.MaxRecvMsgSize),
		grpc.MaxConcurrentStreams(cfg.MaxConcurrentStreams),
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle:     5 * time.Minute,
			MaxConnectionAge:      30 * time.Minute,
			MaxConnectionAgeGrace: 10 * time.Second,
			Time:                  2 * time.Minute,
			Timeout:               20 * time.Second,
		}),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             30 * time.Second,
			PermitWithoutStream: true,
		}),
		// OpenTelemetry gRPC interceptors for auto-tracing
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
	}

	grpcServer := grpc.NewServer(opts...)

	// Register the rate limit service handler
	handler := NewHandler(svc, logger)
	ratelimitv1.RegisterRateLimitServiceServer(grpcServer, handler)

	// Register health check service
	healthSrv := health.NewServer()
	healthpb.RegisterHealthServer(grpcServer, healthSrv)
	healthSrv.SetServingStatus("sentinel.ratelimit.v1.RateLimitService", healthpb.HealthCheckResponse_SERVING)

	// Enable gRPC reflection for debugging with grpcurl
	reflection.Register(grpcServer)

	// Create listener
	addr := fmt.Sprintf(":%d", cfg.Port)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("failed to listen on %s: %w", addr, err)
	}

	// Create metrics HTTP server
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	metricsServer := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.MetricsPort),
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	return &Server{
		grpcServer:    grpcServer,
		healthServer:  healthSrv,
		metricsServer: metricsServer,
		listener:      lis,
		logger:        logger,
		cfg:           cfg,
	}, nil
}

// Serve starts the gRPC and metrics servers.
func (s *Server) Serve() error {
	// Start metrics server in background
	go func() {
		s.logger.Info("metrics server starting",
			slog.Int("port", s.cfg.MetricsPort),
		)
		if err := s.metricsServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			s.logger.Error("metrics server error", slog.String("error", err.Error()))
		}
	}()

	s.logger.Info("gRPC server starting",
		slog.Int("port", s.cfg.Port),
		slog.String("address", s.listener.Addr().String()),
	)

	return s.grpcServer.Serve(s.listener)
}

// GracefulStop gracefully stops the gRPC server and metrics server.
func (s *Server) GracefulStop() {
	s.logger.Info("initiating graceful shutdown...")
	s.healthServer.SetServingStatus("sentinel.ratelimit.v1.RateLimitService", healthpb.HealthCheckResponse_NOT_SERVING)
	s.grpcServer.GracefulStop()
	_ = s.metricsServer.Close()
	s.logger.Info("server stopped")
}
