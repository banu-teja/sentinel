.PHONY: all build run test lint proto clean docker-build docker-up docker-down help

# ──────────────────────────────────────────────────────────────
# Variables
# ──────────────────────────────────────────────────────────────
APP_NAME     := sentinel
GO           := go
GOFLAGS      := -race
BIN_DIR      := bin
PROTO_DIR    := api/proto
GEN_DIR      := gen
CONFIG       := configs/sentinel.yaml
DOCKER_COMPOSE := deployments/docker/docker-compose.yml

# ──────────────────────────────────────────────────────────────
# Default
# ──────────────────────────────────────────────────────────────
all: lint test build ## Run lint, test, and build

# ──────────────────────────────────────────────────────────────
# Build & Run
# ──────────────────────────────────────────────────────────────
build: ## Build the sentinel binary
	$(GO) build $(GOFLAGS) -o $(BIN_DIR)/$(APP_NAME) ./cmd/server

run: build ## Build and run the sentinel server
	./$(BIN_DIR)/$(APP_NAME) --config $(CONFIG)

# ──────────────────────────────────────────────────────────────
# Testing
# ──────────────────────────────────────────────────────────────
test: ## Run unit tests
	$(GO) test $(GOFLAGS) ./... -v -count=1

test-integration: ## Run integration tests (requires Docker)
	$(GO) test $(GOFLAGS) -tags=integration ./tests/integration/... -v -count=1

test-coverage: ## Run tests with coverage report
	$(GO) test $(GOFLAGS) ./... -coverprofile=coverage.out -covermode=atomic
	$(GO) tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: coverage.html"

# ──────────────────────────────────────────────────────────────
# Code Quality
# ──────────────────────────────────────────────────────────────
lint: ## Run golangci-lint
	golangci-lint run ./...

fmt: ## Format Go code
	$(GO) fmt ./...
	goimports -w .

vet: ## Run go vet
	$(GO) vet ./...

# ──────────────────────────────────────────────────────────────
# Protobuf
# ──────────────────────────────────────────────────────────────
proto: ## Generate protobuf and gRPC stubs
	buf generate

proto-lint: ## Lint protobuf files
	buf lint

proto-breaking: ## Check for protobuf breaking changes
	buf breaking --against '.git#branch=main'

# ──────────────────────────────────────────────────────────────
# Docker
# ──────────────────────────────────────────────────────────────
docker-build: ## Build Docker image
	docker build -f deployments/docker/Dockerfile -t $(APP_NAME):latest .

docker-up: ## Start all services via docker-compose
	docker compose -f $(DOCKER_COMPOSE) up -d

docker-down: ## Stop all services
	docker compose -f $(DOCKER_COMPOSE) down

docker-logs: ## Tail logs from all services
	docker compose -f $(DOCKER_COMPOSE) logs -f

# ──────────────────────────────────────────────────────────────
# Cleanup
# ──────────────────────────────────────────────────────────────
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR) $(GEN_DIR) coverage.out coverage.html

# ──────────────────────────────────────────────────────────────
# Help
# ──────────────────────────────────────────────────────────────
help: ## Show this help message
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-20s\033[0m %s\n", $$1, $$2}'
