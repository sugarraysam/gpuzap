GO      ?= go
TOOL    := $(GO) tool -modfile=tools/go.mod
BIN     := bin/gpuzap
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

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

KERNELS ?= 6.6 6.8 6.12 6.18 stable

.PHONY: test-kernel
test-kernel: ## Run the linux/ tests as root in a QEMU VM on each of KERNELS (needs docker, qemu)
	for k in $(KERNELS); do sh hack/test-vm.sh $$k ./linux/... || exit 1; done

# Apple clang has no BPF target, so the eBPF C is compiled by a pinned clang in
# a container on every platform; CI checks the committed objects match.
BPF_IMAGE := ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
BPF_ARCH  := $(shell docker version -f '{{.Server.Arch}}' 2>/dev/null)

.PHONY: generate
generate: ## Compile the eBPF C programs with bpf2go
	CGO_ENABLED=0 GOOS=linux GOARCH=$(BPF_ARCH) $(GO) build -modfile=tools/go.mod -o bin/linux/bpf2go github.com/cilium/ebpf/cmd/bpf2go
	docker run --rm -v "$(CURDIR):/src" -w /src $(BPF_IMAGE) sh hack/generate-bpf.sh

.PHONY: check-generate
check-generate: generate ## Fail if the committed eBPF objects are stale
	git diff --exit-code -- '*_bpfel.go' '*_bpfel.o'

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
ci: check-tidy lint test build build-linux vuln actionlint ## Everything CI runs

.PHONY: clean
clean: ## Remove build output
	rm -rf bin dist
