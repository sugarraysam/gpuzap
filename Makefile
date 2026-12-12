GO      ?= go
TOOL    := $(GO) tool -modfile=tools/go.mod
BIN     := bin/gpuzap
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build bin/gpuzap for the host platform
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/gpuzap

.PHONY: build-linux
build-linux: ## Cross-build static linux/amd64 and linux/arm64 binaries into dist/
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o dist/gpuzap-linux-$$arch ./cmd/gpuzap || exit 1; \
	done

.PHONY: test
test: ## Run unit tests with the race detector
	$(GO) test -race -shuffle=on -count=1 ./...

.PHONY: cover
cover: ## Run unit tests and print per-function coverage
	$(GO) test -count=1 -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -1

.PHONY: fmt
fmt: ## Format code (gofumpt + goimports)
	$(TOOL) golangci-lint fmt

.PHONY: lint
lint: ## Run golangci-lint
	$(TOOL) golangci-lint run

.PHONY: lint-fix
lint-fix: ## Run golangci-lint and apply its fixes
	$(TOOL) golangci-lint run --fix

.PHONY: vuln
vuln: ## Scan dependencies for known vulnerabilities
	$(TOOL) govulncheck ./...

.PHONY: actionlint
actionlint: ## Lint GitHub Actions workflows
	$(TOOL) actionlint

.PHONY: tidy
tidy: ## Tidy go.mod in the main and tools modules
	$(GO) mod tidy
	$(GO) -C tools mod tidy

.PHONY: check-tidy
check-tidy: ## Fail if go.mod or go.sum need tidying
	$(GO) mod tidy -diff
	$(GO) -C tools mod tidy -diff

.PHONY: ci
ci: check-tidy lint test build vuln actionlint ## Everything CI runs

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist coverage.out
