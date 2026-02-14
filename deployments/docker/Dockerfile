# ──────────────────────────────────────────────────────────────
# Stage 1: Build
# ──────────────────────────────────────────────────────────────
FROM golang:1-alpine AS builder

RUN apk add --no-cache git ca-certificates

WORKDIR /app

# Cache dependency downloads
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the binary with optimizations
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -ldflags="-s -w" -o /sentinel ./cmd/server

# ──────────────────────────────────────────────────────────────
# Stage 2: Runtime (Distroless)
# ──────────────────────────────────────────────────────────────
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=builder /sentinel /sentinel
COPY --from=builder /app/deployments/docker/sentinel-docker.yaml /configs/sentinel.yaml

# gRPC port
EXPOSE 50051
# Metrics port
EXPOSE 9090

USER nonroot:nonroot

ENTRYPOINT ["/sentinel"]
CMD ["--config", "/configs/sentinel.yaml"]
