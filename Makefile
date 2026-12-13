GO      ?= go
TOOL    := $(GO) tool -modfile=tools/go.mod
BIN     := bin/gpuzap
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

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

.PHONY: test-root
test-root: ## Run the tests that need root (eBPF, systemd) on this Linux host
	$(GO) test -c -o bin/root-tests/ ./linux/...
	for t in bin/root-tests/*.test; do sudo $$t -test.v || exit 1; done

.PHONY: test-e2e
test-e2e: ## Run the e2e suite: the gpuzap binary against the fakenvidia emulator
	$(GO) test -count=1 -v ./internal/e2e/

RESETS ?= 20

.PHONY: test-hw
test-hw: build ## Run the e2e suite as root on this machine's NVIDIA GPUs, which it resets (RESETS=20)
	$(GO) test -c -o bin/e2e.test ./internal/e2e
	sudo env GPUZAP_E2E_VENDOR=nvidia GPUZAP_E2E_BINARY=$(CURDIR)/$(BIN) GPUZAP_E2E_RESETS=$(RESETS) \
		GPUZAP_E2E_REPORT=$(CURDIR)/bin/e2e-report.md bin/e2e.test -test.v -test.count=1

KERNELS ?= 6.6 6.8 6.12 6.18 stable

.PHONY: test-kernel
test-kernel: ## Run the linux/ tests as root in a QEMU VM on each of KERNELS (needs docker, qemu)
	for k in $(KERNELS); do sh hack/test-vm.sh $$k ./linux/... || exit 1; done

# Apple clang has no BPF target, so go generate runs in a pinned Go image with
# clang on every platform; CI checks the committed objects match.
BPF_IMAGE := golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c

.PHONY: generate
generate: ## Compile the eBPF C programs: go generate ./... in $(BPF_IMAGE)
	docker run --rm -v "$(CURDIR):/src" -w /src $(BPF_IMAGE) sh hack/generate-bpf.sh

.PHONY: check-generate
check-generate: generate ## Fail if the committed eBPF objects are stale
	git diff --exit-code -- '*_bpfel.go' '*_bpfel.o'

.PHONY: fmt
fmt: ## Format code (gofumpt + goimports)
	$(TOOL) golangci-lint fmt

.PHONY: lint
lint: ## Run golangci-lint, also for GOOS=linux on other hosts
	$(TOOL) golangci-lint run
ifneq ($(shell $(GO) env GOOS),linux)
	GOOS=linux $$($(TOOL) -n golangci-lint) run
endif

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
ci: check-tidy lint test build build-linux vuln actionlint ## Everything CI runs

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist
