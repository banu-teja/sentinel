package grpc

import (
	"context"
	"log/slog"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	ratelimitv1 "github.com/banu-teja/sentinel/gen/go/v1"
	"github.com/banu-teja/sentinel/internal/domain"
	"github.com/banu-teja/sentinel/internal/service"
)

// Handler implements the RateLimitServiceServer gRPC interface.
type Handler struct {
	ratelimitv1.UnimplementedRateLimitServiceServer
	svc    *service.RateLimitService
	logger *slog.Logger
}

// NewHandler creates a new gRPC handler.
func NewHandler(svc *service.RateLimitService, logger *slog.Logger) *Handler {
	return &Handler{
		svc:    svc,
		logger: logger,
	}
}

// ShouldAllow handles a single rate limit check request.
func (h *Handler) ShouldAllow(ctx context.Context, req *ratelimitv1.ShouldAllowRequest) (*ratelimitv1.ShouldAllowResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "request is required")
	}

	domainReq := toDomainRequest(req)

	decision, err := h.svc.ShouldAllow(ctx, domainReq)
	if err != nil {
		h.logger.Error("ShouldAllow failed",
			slog.String("key", req.GetKey()),
			slog.String("descriptor", req.GetDescriptor_()),
			slog.String("error", err.Error()),
		)
		return nil, status.Errorf(codes.Internal, "rate limit check failed: %v", err)
	}

	return toProtoResponse(decision), nil
}

// ShouldAllowBatch handles multiple rate limit checks in a single round-trip.
func (h *Handler) ShouldAllowBatch(ctx context.Context, req *ratelimitv1.ShouldAllowBatchRequest) (*ratelimitv1.ShouldAllowBatchResponse, error) {
	if req == nil || len(req.Requests) == 0 {
		return nil, status.Error(codes.InvalidArgument, "at least one request is required")
	}

	responses := make([]*ratelimitv1.ShouldAllowResponse, len(req.Requests))

	for i, r := range req.Requests {
		domainReq := toDomainRequest(r)
		decision, err := h.svc.ShouldAllow(ctx, domainReq)
		if err != nil {
			h.logger.Error("ShouldAllowBatch item failed",
				slog.Int("index", i),
				slog.String("key", r.GetKey()),
				slog.String("error", err.Error()),
			)
			// On error, fail-open for this specific request
			decision = domain.Decision{
				Allowed: true,
				Reason:  domain.ReasonErrorFailOpen,
			}
		}
		responses[i] = toProtoResponse(decision)
	}

	return &ratelimitv1.ShouldAllowBatchResponse{
		Responses: responses,
	}, nil
}

// toDomainRequest converts a proto request to a domain request.
func toDomainRequest(req *ratelimitv1.ShouldAllowRequest) domain.Request {
	tokens := req.GetTokensRequested()
	if tokens <= 0 {
		tokens = 1
	}
	return domain.Request{
		Key:             req.GetKey(),
		Descriptor:      req.GetDescriptor_(),
		TokensRequested: tokens,
		Metadata:        req.GetMetadata(),
	}
}

// toProtoResponse converts a domain decision to a proto response.
func toProtoResponse(d domain.Decision) *ratelimitv1.ShouldAllowResponse {
	resp := &ratelimitv1.ShouldAllowResponse{
		Allowed:         d.Allowed,
		RemainingTokens: d.Remaining,
		Limit:           d.Limit,
		ResetTimeMs:     d.ResetAt.UnixMilli(),
		DecisionReason:  toProtoReason(d.Reason),
	}

	if d.RetryAfter > 0 {
		resp.RetryAfter = durationpb.New(d.RetryAfter)
	}

	return resp
}

// toProtoReason maps domain reason to proto reason.
func toProtoReason(r domain.DecisionReason) ratelimitv1.DecisionReason {
	switch r {
	case domain.ReasonWithinQuota:
		return ratelimitv1.DecisionReason_DECISION_REASON_WITHIN_QUOTA
	case domain.ReasonQuotaExceeded:
		return ratelimitv1.DecisionReason_DECISION_REASON_QUOTA_EXCEEDED
	case domain.ReasonCacheHitBlocked:
		return ratelimitv1.DecisionReason_DECISION_REASON_CACHE_HIT_BLOCKED
	case domain.ReasonErrorFailOpen:
		return ratelimitv1.DecisionReason_DECISION_REASON_ERROR_FAIL_OPEN
	case domain.ReasonNoPolicy:
		return ratelimitv1.DecisionReason_DECISION_REASON_NO_POLICY
	default:
		return ratelimitv1.DecisionReason_DECISION_REASON_UNSPECIFIED
	}
}
