GO      ?= go
TOOL    := $(GO) tool -modfile=tools/go.mod
BIN     := bin/gpuzap
HOST_GOOS := $(shell $(GO) env GOOS)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
GORELEASER := $(GO) run github.com/goreleaser/goreleaser/v2@v2.20.6

.DEFAULT_GOAL := help

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

.PHONY: build
build: ## Build bin/gpuzap for the host platform
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BIN) ./cmd/gpuzap

.PHONY: build-emulator
build-emulator: ## Build bin/gpuzap-emulator: the CLI plus the fakehost emulator, for development only
	CGO_ENABLED=0 $(GO) build -tags emulator -trimpath -ldflags '$(LDFLAGS)' -o bin/gpuzap-emulator ./cmd/gpuzap

.PHONY: build-linux
build-linux: ## Cross-build static linux/amd64 and linux/arm64 binaries into dist/
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o dist/gpuzap-linux-$$arch ./cmd/gpuzap || exit 1; \
	done

.PHONY: snapshot
snapshot: ## Build the release binaries and checksums.txt into dist/, unsigned and unpublished
	$(GORELEASER) release --snapshot --clean --skip=sign,sbom

export CLIFF_IMAGE := orhunp/git-cliff:2.14.2@sha256:1e696a381a1b0366bb6ccbb6bd4e50e73473fda88eab3a757b95e0d0d66c9531

.PHONY: changelog
changelog: ## Print the CHANGELOG.md section the next release would add (needs docker)
	sh hack/release.sh preview auto

.PHONY: release
release: ## Release VERSION (vX.Y.Z[-pre], patch, minor, major or auto): CHANGELOG PR, auto-merge, signed tag, publish
	sh hack/release.sh release $(VERSION)

.PHONY: release-pr
release-pr: ## Open only the PR that adds VERSION to CHANGELOG.md
	sh hack/release.sh pr $(VERSION)

.PHONY: tag
tag: ## Sign and push tag VERSION on origin/main, once its release PR is merged; CI publishes it
	sh hack/release.sh tag $(VERSION)

.PHONY: publish
publish: ## Publish the tagged HEAD as a signed GitHub release (CI: release.yml)
	$(GORELEASER) release --clean --release-notes=$(RELEASE_NOTES)

.PHONY: test
test: ## Run unit tests with the race detector, with and without the emulator build tag
	$(GO) test -race -shuffle=on -count=1 ./...
	$(GO) test -race -shuffle=on -count=1 -tags emulator ./internal/cli/...

.PHONY: test-root
test-root: ## Run the tests that need root (eBPF, systemd) on this Linux host
	$(GO) test -c -o bin/root-tests/ ./linux/...
	for t in bin/root-tests/*.test; do sudo $$t -test.v || exit 1; done

KERNELS ?= 6.6 6.8 6.12 6.18 stable

.PHONY: test-kernel
test-kernel: ## Run the linux/ tests as root in a QEMU VM on each of KERNELS (needs docker, qemu)
	for k in $(KERNELS); do sh hack/test-vm.sh $$k ./linux/... || exit 1; done

E2E_SCENARIOS ?= $(notdir $(patsubst %/,%,$(dir $(wildcard e2e/molecule/*/molecule.yml))))
E2E_JOBS      ?= 2

.PHONY: e2e-scenarios
e2e-scenarios: ## Print the e2e scenarios, one per e2e/molecule/<scenario>/molecule.yml
	@echo $(E2E_SCENARIOS)

.PHONY: e2e-build
e2e-build: build-linux ## Cross-build the e2e test binaries, one per layer of e2e/tests, into dist/ (with E2E_COVER set, gpuzap is built with -cover)
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) test -c -tags e2e -o dist/e2e-linux-$$arch/ ./e2e/tests/... || exit 1; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -trimpath -o dist/gpu-hold-linux-$$arch ./e2e/internal/gpuhold || exit 1; \
		if [ -n "$(E2E_COVER)" ]; then \
			CGO_ENABLED=0 GOOS=linux GOARCH=$$arch $(GO) build -cover -coverpkg=$(COVER_PKGS) -trimpath -ldflags '$(LDFLAGS)' -o dist/gpuzap-linux-$$arch ./cmd/gpuzap || exit 1; \
		fi; \
	done

# One molecule process per scenario: its --workers needs a galaxy.yml.
.PHONY: e2e
e2e: e2e-build ## Run the e2e scenarios in QEMU VMs, E2E_JOBS at once (E2E_SCENARIOS="no-gpu ..."; needs qemu, uv)
	$(MAKE) -j $(E2E_JOBS) $(addprefix e2e-,$(E2E_SCENARIOS))

e2e-%:
	cd e2e && uv run --locked molecule -c molecule/base.yml test -s $*

COVER_DIR ?= bin/cover
# gpuzap's own packages, without the emulator, the e2e tooling and hack/.
COVER_PKGS := $(shell $(GO) list ./... | grep -v -E '/(e2e|hack|internal/fakehost|vendors/internal/skeleton)(/|$$)' | paste -sd, -)

.PHONY: cover
cover: ## Measure what unit, kernel and e2e tests cover, alone and together, into COVER_DIR (KERNELS, E2E_SCENARIOS)
	rm -rf $(COVER_DIR)
	$(MAKE) cover-unit cover-kernel cover-e2e
	sh hack/cover-report.sh $(COVER_DIR)

.PHONY: cover-unit
cover-unit: ## Unit tests' coverage, with and without the emulator tag, into COVER_DIR/{unit,emulator} (in $(BPF_IMAGE) off Linux)
ifeq ($(HOST_GOOS),linux)
	sh hack/cover-unit.sh $(COVER_DIR) '$(COVER_PKGS)'
else
	docker run --rm --user "$$(id -u):$$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/go-build -e GOFLAGS=-buildvcs=false \
		-e GOMODCACHE=/go/pkg/mod -v "$$($(GO) env GOMODCACHE):/go/pkg/mod" \
		-v "$(CURDIR):/src" -w /src $(BPF_IMAGE) sh hack/cover-unit.sh $(COVER_DIR) '$(COVER_PKGS)'
endif

.PHONY: cover-kernel
cover-kernel: ## The linux/ root tests' coverage in the test-kernel VMs into COVER_DIR/kernel (KERNELS)
	for k in $(KERNELS); do COVER_DIR=$(abspath $(COVER_DIR))/kernel COVER_PKGS='$(COVER_PKGS)' sh hack/test-vm.sh $$k ./linux/... || exit 1; done

.PHONY: cover-e2e
cover-e2e: ## The e2e scenarios' coverage, gpuzap built with -cover, into COVER_DIR/e2e (E2E_SCENARIOS)
	$(MAKE) e2e E2E_COVER=$(abspath $(COVER_DIR))/e2e
	for f in $(COVER_DIR)/e2e/*.tgz; do mkdir -p "$${f%.tgz}" && tar -xzf "$$f" -C "$${f%.tgz}" && rm "$$f"; done

.PHONY: cover-report
cover-report: ## Print COVER_DIR's coverage per package, per tier, as Markdown; write cover.out, cover.html, index.html and coverage.json
	sh hack/cover-report.sh $(COVER_DIR)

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
lint: ## Run golangci-lint, with and without the emulator build tag, also for linux when the host is not
	$(TOOL) golangci-lint run
	$(TOOL) golangci-lint run --build-tags emulator
	$(call lint-linux)
	GOOS=linux "$$($(TOOL) -n golangci-lint)" run --build-tags e2e ./e2e/...

.PHONY: lint-fix
lint-fix: ## Run golangci-lint and apply its fixes
	$(TOOL) golangci-lint run --fix
	$(call lint-linux,--fix)

# `GOOS=linux go tool` builds a linux binary this host cannot run, so run the
# host's binary with GOOS=linux.
ifeq ($(HOST_GOOS),linux)
lint-linux =
else
lint-linux = GOOS=linux "$$($(TOOL) -n golangci-lint)" run $(1)
endif

.PHONY: vuln
vuln: ## Scan dependencies for known vulnerabilities
	$(TOOL) govulncheck ./...

.PHONY: actionlint
actionlint: ## Lint GitHub Actions workflows
	$(TOOL) actionlint

.PHONY: apidiff
apidiff: ## Fail if HEAD breaks the public API since APIDIFF_BASE (default: the latest v* tag)
	sh hack/apidiff.sh $(APIDIFF_BASE)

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
