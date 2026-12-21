# Makefile for virtdock. `make help` lists the targets.

# bash, so recipes can use pipefail; -e stops a recipe at its first failure.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

RED    = \033[0;31m
GREEN  = \033[0;32m
YELLOW = \033[0;33m
BLUE   = \033[0;34m
CYAN   = \033[0;36m
BOLD   = \033[1m
RESET  = \033[0m

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
IMAGE   ?= ghcr.io/virtdock/virtdock
CHART   := charts/virtdock
WEB_DIR := web

# Tools live in bin/tools (git-ignored), apart from the binary so `make clean`
# keeps them.
LOCALBIN ?= $(shell pwd)/bin/tools
$(LOCALBIN):
	@mkdir -p $(LOCALBIN)

GOLANGCI_LINT_VERSION ?= latest
GOSEC_VERSION ?= latest
GOVULNCHECK_VERSION ?= latest
NFPM_VERSION ?= v2.49.0

# Scanners read the compiler's export data, so one built by an older Go can
# fail on code built by a newer one. Each tool is installed under a name with
# its version and the Go that built it (bin/tools/<tool> links to it), so a
# Go upgrade installs it afresh.
GO_RUNNING      := $(shell go env GOVERSION)
GOLANGCI_LINT   := $(LOCALBIN)/golangci-lint
GOSEC           := $(LOCALBIN)/gosec
GOVULNCHECK     := $(LOCALBIN)/govulncheck
NFPM            := $(LOCALBIN)/nfpm
GOLANGCI_LINT_BIN := $(GOLANGCI_LINT)-$(GOLANGCI_LINT_VERSION)-$(GO_RUNNING)
GOSEC_BIN       := $(GOSEC)-$(GOSEC_VERSION)-$(GO_RUNNING)
GOVULNCHECK_BIN := $(GOVULNCHECK)-$(GOVULNCHECK_VERSION)-$(GO_RUNNING)
NFPM_BIN        := $(NFPM)-$(NFPM_VERSION)-$(GO_RUNNING)

# The binary has three variants: the default, `pam` (PAM login, cgo) and
# `noweb` (no embedded UI, for `make dev`). Checks run on each, since files
# behind a build tag are invisible to the others.
GO_TAGS := "" pam noweb

.DEFAULT_GOAL := build

##@ Help
.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make $(CYAN)<target>$(RESET)\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  $(CYAN)%-18s$(RESET) %s\n", $$1, $$2 } /^##@/ { printf "\n$(BOLD)%s$(RESET)\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development
.PHONY: dev dev-backend dev-web dev-plugins
dev: ## Backend on :8080 + Vite with hot reload on :5173 (config: ./config.yaml).
	@$(MAKE) --no-print-directory -j2 dev-backend dev-web

# Uses ./config.yaml (git-ignored; missing or empty = defaults, no nodes).
# Nodes added or removed in the UI are saved in that file.
# Plugin checkouts next to this repository (a directory with plugin.json,
# e.g. ../alerts) are built for this machine and run as dev plugins.
# PLUGINS="../alerts" picks them; PLUGINS= runs none.
PLUGINS ?= $(patsubst %/plugin.json,%,$(wildcard ../*/plugin.json))
comma := ,
empty :=
space := $(empty) $(empty)

dev-backend: node-cli dev-plugins ## Run only the Go backend for development.
	@go run -tags noweb ./cmd/virtdock --config config.yaml --writable-config --debug \
		--plugin-dev "$(subst $(space),$(comma),$(strip $(PLUGINS)))"

dev-plugins: ## Build the plugin checkouts in PLUGINS (backend + UI) for make dev.
	@for p in $(PLUGINS); do \
		printf "$(CYAN)building plugin $$p...$(RESET)\n"; \
		$(MAKE) --no-print-directory -C $$p dev >/dev/null || exit 1; \
	done

dev-web: $(WEB_DIR)/node_modules ## Run only the Vite dev server.
	@cd $(WEB_DIR) && npm run dev -- --host

.PHONY: icons
icons: ## Regenerate the favicon and app icons from web/src/lib/brand.ts (needs Chrome).
	@cd $(WEB_DIR) && node scripts/icons.mjs

##@ Build
.PHONY: all build build-pam web build-go node-cli
all: build

build: web node-cli ## Build bin/virtdock: one static binary with the UI embedded.
	@printf "$(CYAN)Building bin/virtdock $(VERSION)...$(RESET)\n"
	@CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/virtdock ./cmd/virtdock
	@printf "$(GREEN)✓ Built $(BOLD)bin/virtdock$(RESET)\n"

# virtdock-node, the command that sets up a new node. virtdock serves it to
# the machines it sets up from next to its own binary, /usr/lib/virtdock or
# ./bin, and otherwise downloads it from its GitHub release.
NODE_CLI_ARCHES := amd64 arm64
NODE_CLI_DIR ?= bin

node-cli: ## Build virtdock-node (node setup) for linux amd64 and arm64 into bin/.
	@for arch in $(NODE_CLI_ARCHES); do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags '$(LDFLAGS)' \
			-o $(NODE_CLI_DIR)/virtdock-node_linux_$$arch ./cmd/virtdock-node || exit 1; \
	done
	@printf "$(GREEN)✓ Built $(BOLD)$(NODE_CLI_DIR)/virtdock-node_linux_*$(RESET)\n"

build-pam: web ## Build bin/virtdock with PAM login (cgo + libpam headers).
	@printf "$(CYAN)Building bin/virtdock with PAM...$(RESET)\n"
	@CGO_ENABLED=1 go build -tags pam -trimpath -ldflags '$(LDFLAGS)' -o bin/virtdock ./cmd/virtdock
	@printf "$(GREEN)✓ Built $(BOLD)bin/virtdock$(RESET)$(GREEN) (PAM)$(RESET)\n"

web: $(WEB_DIR)/node_modules ## Build the Svelte UI into web/build (embedded by go build).
	@printf "$(CYAN)Building the web UI...$(RESET)\n"
	@cd $(WEB_DIR) && npm run build
	@printf "$(GREEN)✓ Web UI built: $(BOLD)$(WEB_DIR)/build$(RESET)\n"

build-go: web-stub ## Compile every Go package in each build variant (no UI build).
	@for tags in $(GO_TAGS); do \
		printf "$(CYAN)go build (tags: $${tags:-default})...$(RESET)\n"; \
		go build -tags "$$tags" ./...; \
	done
	@printf "$(GREEN)✓ Go build complete$(RESET)\n"

# web/embed.go embeds web/build, so the default variant does not even compile
# until it holds a file. Checks that do not need the real UI get a
# placeholder instead of a full frontend build; `make web` replaces it.
.PHONY: web-stub
web-stub:
	@mkdir -p $(WEB_DIR)/build
	@[ -n "$$(ls -A $(WEB_DIR)/build 2>/dev/null)" ] || \
		printf 'placeholder so //go:embed all:build resolves; run make web\n' > $(WEB_DIR)/build/.embed-placeholder

$(WEB_DIR)/node_modules: $(WEB_DIR)/package-lock.json
	@printf "$(CYAN)Installing frontend dependencies...$(RESET)\n"
	@cd $(WEB_DIR) && npm ci
	@touch $@

##@ Containers
.PHONY: docker compose-up compose-down compose-cluster-up compose-cluster-down
docker: ## Build the container image $(IMAGE):$(VERSION) for this machine.
	@printf "$(CYAN)Building $(IMAGE):$(VERSION)...$(RESET)\n"
	@docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):$(VERSION) .
	@printf "$(GREEN)✓ Built $(BOLD)$(IMAGE):$(VERSION)$(RESET)\n"

compose-up: ## Build from this checkout and start the compose demo on http://127.0.0.1:8080.
	@VIRTDOCK_VERSION=dev docker compose up --build --detach
	@printf "$(GREEN)✓ virtdock is on $(BOLD)http://127.0.0.1:8080$(RESET)$(GREEN) -- stop it with make compose-down$(RESET)\n"

compose-down: ## Stop the compose demo (keeps its data volume).
	@docker compose down

compose-cluster-up: ## Build and start three instances with postgres, valkey and a load balancer on http://127.0.0.1:8080.
	@VIRTDOCK_VERSION=dev docker compose -f compose.cluster.yaml up --build --detach
	@printf "$(GREEN)✓ virtdock is on $(BOLD)http://127.0.0.1:8080$(RESET)$(GREEN) (instances on 8081-8083) -- stop it with make compose-cluster-down$(RESET)\n"

compose-cluster-down: ## Stop the multi-instance compose setup (keeps its postgres volume).
	@docker compose -f compose.cluster.yaml down

##@ Code sanity
.PHONY: fmt fmt-check tidy-check vet lint lint-frontend check-frontend
fmt: ## Format the Go code.
	@gofmt -w $$(go list -f '{{.Dir}}' ./...)
	@printf "$(GREEN)✓ Formatted$(RESET)\n"

fmt-check: ## Fail if any Go file is not gofmt-formatted (make fmt fixes it).
	@printf "$(CYAN)Checking Go formatting...$(RESET)\n"
	@unformatted=$$(gofmt -l $$(go list -e -f '{{.Dir}}' ./...)); \
	if [ -n "$$unformatted" ]; then \
		printf "$(RED)✗ Not gofmt-formatted -- run $(BOLD)make fmt$(RESET)$(RED):$(RESET)\n$$unformatted\n"; \
		exit 1; \
	fi
	@printf "$(GREEN)✓ Formatting OK$(RESET)\n"

tidy-check: ## Fail if go.mod/go.sum are not tidy (go mod tidy fixes it).
	@printf "$(CYAN)Checking go.mod and go.sum...$(RESET)\n"
	@go mod tidy -diff || { printf "$(RED)✗ go.mod/go.sum are not tidy -- run $(BOLD)go mod tidy$(RESET)\n"; exit 1; }
	@printf "$(GREEN)✓ Modules tidy$(RESET)\n"

vet: web-stub ## Run go vet on each build variant.
	@for tags in $(GO_TAGS); do \
		printf "$(CYAN)go vet (tags: $${tags:-default})...$(RESET)\n"; \
		go vet -tags "$$tags" ./...; \
	done
	@printf "$(GREEN)✓ Vet complete$(RESET)\n"

lint: golangci-lint web-stub ## Run golangci-lint on each build variant.
	@for tags in $(GO_TAGS); do \
		printf "$(CYAN)golangci-lint (tags: $${tags:-default})...$(RESET)\n"; \
		$(GOLANGCI_LINT) run --timeout 5m --build-tags "$$tags" ./...; \
	done
	@printf "$(GREEN)✓ Lint complete$(RESET)\n"

lint-frontend: $(WEB_DIR)/node_modules ## Lint the frontend (ESLint).
	@printf "$(CYAN)Running ESLint...$(RESET)\n"
	@cd $(WEB_DIR) && npm run lint
	@printf "$(GREEN)✓ ESLint clean$(RESET)\n"

check-frontend: $(WEB_DIR)/node_modules ## Type-check the frontend (svelte-check).
	@printf "$(CYAN)Running svelte-check...$(RESET)\n"
	@cd $(WEB_DIR) && npm run check
	@printf "$(GREEN)✓ Type check clean$(RESET)\n"

##@ Tests
.PHONY: test test-frontend
test: web-stub ## Run the Go tests with the race detector and coverage (coverage.html).
	@printf "$(CYAN)Running Go tests...$(RESET)\n"
	@go test -race -coverprofile=coverage.out ./...
	@go tool cover -html=coverage.out -o coverage.html
	@printf "$(GREEN)✓ Go tests passed -- coverage: $(BOLD)coverage.html$(RESET)\n"

test-frontend: $(WEB_DIR)/node_modules ## Run the frontend unit tests (Vitest).
	@printf "$(CYAN)Running Vitest...$(RESET)\n"
	@cd $(WEB_DIR) && npm test
	@printf "$(GREEN)✓ Frontend tests passed$(RESET)\n"

##@ Linux packages
# .deb and .rpm with the systemd unit, PAM service and default config from
# packaging/. The release workflow builds them for amd64 and arm64 with a PAM
# binary compiled against an old glibc (AlmaLinux 8), so they install on
# Debian 10+, Ubuntu 20.04+ and RHEL 8+.
BINARY ?= bin/virtdock
PKG_ARCH ?= $(shell go env GOARCH)
PKG_VERSION ?= $(if $(filter v%,$(VERSION)),$(patsubst v%,%,$(VERSION)),0.0.0-dev)

.PHONY: packages
packages: install-nfpm node-cli ## Build .deb and .rpm into dist/ from BINARY (a linux PAM build: make build-pam).
	@test -x $(BINARY) || { printf "$(RED)✗ $(BINARY) missing; run make build-pam on Linux$(RESET)\n"; exit 1; }
	@mkdir -p dist
	@for p in deb rpm; do \
		VERSION=$(PKG_VERSION) ARCH=$(PKG_ARCH) BINARY=$(BINARY) $(NFPM) package -f packaging/nfpm.yaml -p $$p -t dist/ || exit 1; \
	done
	@printf "$(GREEN)✓ Packages in $(BOLD)dist/$(RESET)\n"

##@ Helm
# Releases package the chart with version and appVersion from the tag
# (.github/workflows/release.yml); CHART_VERSION=1.2.3 does the same here.
CHART_VERSION ?=

.PHONY: helm-lint helm-template helm-package
helm-lint: ## Lint the chart (strict) with default values and every ci/*-values.yaml.
	@printf "$(CYAN)Linting $(CHART)...$(RESET)\n"
	@helm lint --strict $(CHART)
	@for f in $(CHART)/ci/*-values.yaml; do \
		printf "$(CYAN)Linting $(CHART) with $$f...$(RESET)\n"; \
		helm lint --strict $(CHART) -f $$f; \
	done
	@printf "$(GREEN)✓ Chart lint clean$(RESET)\n"

helm-template: ## Render the chart (defaults and every ci/*-values.yaml) into bin/helm-template/.
	@printf "$(CYAN)Rendering $(CHART)...$(RESET)\n"
	@mkdir -p bin/helm-template
	@helm template virtdock $(CHART) > bin/helm-template/default.yaml
	@for f in $(CHART)/ci/*-values.yaml; do \
		helm template virtdock $(CHART) -f $$f > bin/helm-template/$$(basename $$f); \
	done
	@printf "$(GREEN)✓ Rendered into $(BOLD)bin/helm-template/$(RESET)\n"

helm-package: ## Package the chart into dist/ (CHART_VERSION=1.2.3 sets version and appVersion).
	@mkdir -p dist
	@helm package $(CHART) -d dist $(if $(CHART_VERSION),--version $(CHART_VERSION) --app-version $(CHART_VERSION))

##@ Security
.PHONY: audit gosec govulncheck npm-audit
audit: gosec govulncheck npm-audit ## Run all security scans (gosec, govulncheck, npm audit).
	@printf "$(GREEN)$(BOLD)✓ Audit complete$(RESET)\n"

# G104 (unchecked errors) is left to errcheck in `make lint`, which knows
# which teardown calls have no error worth handling (.golangci.yml).
gosec: install-gosec web-stub ## Static security analysis of the Go code (fails on findings).
	@printf "$(CYAN)Running gosec...$(RESET)\n"
	@$(GOSEC) -quiet -exclude=G104 ./...
	@printf "$(GREEN)✓ gosec clean$(RESET)\n"

govulncheck: install-govulncheck web-stub ## Known vulnerabilities in Go dependencies and stdlib (fails on findings).
	@printf "$(CYAN)Running govulncheck...$(RESET)\n"
	@$(GOVULNCHECK) ./...
	@printf "$(GREEN)✓ govulncheck clean$(RESET)\n"

npm-audit: $(WEB_DIR)/node_modules ## npm audit of the frontend dependencies (fails on high and critical).
	@printf "$(CYAN)Running npm audit...$(RESET)\n"
	@cd $(WEB_DIR) && npm audit --audit-level=high
	@printf "$(GREEN)✓ npm audit clean$(RESET)\n"

##@ Before you push
# Everything CI checks, on this machine. Ordered so the cheapest checks fail
# first and the scans, which need the network, come last; it stops at the
# first failure and says which. Needs Go, Node and helm; the Go tools are
# installed into bin/tools on first use.
PRECHECK_STEPS = fmt-check tidy-check vet lint build-go test \
	lint-frontend check-frontend test-frontend web \
	helm-lint helm-template audit

.PHONY: precheck
precheck: ## Run every check (Go, frontend, chart, security) -- use before commit and push.
	@start=$$SECONDS; \
	for step in $(PRECHECK_STEPS); do \
		printf "\n$(BOLD)$(BLUE)━━ precheck: $$step$(RESET)\n"; \
		$(MAKE) --no-print-directory $$step || { \
			printf "\n$(RED)$(BOLD)✗ precheck failed at: $$step$(RESET)\n"; \
			exit 1; \
		}; \
	done; \
	printf "\n$(GREEN)$(BOLD)✓ precheck passed in $$((SECONDS - start))s -- all %d checks green$(RESET)\n" $(words $(PRECHECK_STEPS))

##@ Dependencies
.PHONY: deps update-deps
deps: ## Download and verify Go modules, install frontend packages.
	@go mod download
	@go mod verify
	@cd $(WEB_DIR) && npm ci
	@printf "$(GREEN)✓ Dependencies ready$(RESET)\n"

# Stays within the current major versions; MAJOR=1 also bumps npm majors (Go
# has none to bump: a new major is a new import path).
update-deps: ## Update Go modules and npm packages (MAJOR=1 for npm majors), then run the checks.
	@printf "$(CYAN)Updating Go modules...$(RESET)\n"
	@go get -u -t ./...
	@go mod tidy
	@printf "$(CYAN)Updating npm packages...$(RESET)\n"
ifeq ($(MAJOR),1)
	@cd $(WEB_DIR) && npx --yes npm-check-updates@latest -u && npm install
else
	@cd $(WEB_DIR) && npm update --save
endif
	@touch $(WEB_DIR)/node_modules
	@$(MAKE) --no-print-directory build-go test check-frontend test-frontend
	@printf "$(GREEN)✓ Dependencies updated -- review: $(BOLD)git diff go.mod $(WEB_DIR)/package.json$(RESET)\n"

##@ Tools
.PHONY: golangci-lint install-gosec install-govulncheck install-nfpm
golangci-lint: $(GOLANGCI_LINT_BIN) ## Install golangci-lint into bin/tools.
	@ln -sf $(notdir $(GOLANGCI_LINT_BIN)) $(GOLANGCI_LINT)
install-gosec: $(GOSEC_BIN) ## Install gosec into bin/tools.
	@ln -sf $(notdir $(GOSEC_BIN)) $(GOSEC)
install-govulncheck: $(GOVULNCHECK_BIN) ## Install govulncheck into bin/tools.
	@ln -sf $(notdir $(GOVULNCHECK_BIN)) $(GOVULNCHECK)
install-nfpm: $(NFPM_BIN) ## Install nfpm into bin/tools.
	@ln -sf $(notdir $(NFPM_BIN)) $(NFPM)

# go-install: $(1) binary path to create, $(2) package, $(3) version.
define go-install
	@set -e; printf "$(CYAN)Installing $(2)@$(3) with $(GO_RUNNING)...$(RESET)\n"; \
	tmp=$$(mktemp -d); \
	GOBIN=$$tmp go install $(2)@$(3) || { rm -rf $$tmp; printf "$(RED)✗ installing $(2) failed$(RESET)\n"; exit 1; }; \
	mv $$tmp/$$(basename $(2)) $(1); rm -rf $$tmp; \
	printf "$(GREEN)✓ Installed $(BOLD)$(1)$(RESET)\n"
endef

$(GOLANGCI_LINT_BIN): | $(LOCALBIN)
	$(call go-install,$@,github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))
$(GOSEC_BIN): | $(LOCALBIN)
	$(call go-install,$@,github.com/securego/gosec/v2/cmd/gosec,$(GOSEC_VERSION))
$(GOVULNCHECK_BIN): | $(LOCALBIN)
	$(call go-install,$@,golang.org/x/vuln/cmd/govulncheck,$(GOVULNCHECK_VERSION))
$(NFPM_BIN): | $(LOCALBIN)
	$(call go-install,$@,github.com/goreleaser/nfpm/v2/cmd/nfpm,$(NFPM_VERSION))

##@ Clean
.PHONY: clean clean-tools
clean: ## Remove build output (keeps bin/tools).
	@rm -rf bin/virtdock bin/virtdock-node_* bin/helm-template dist $(WEB_DIR)/build $(WEB_DIR)/.svelte-kit coverage.out coverage.html
	@printf "$(GREEN)✓ Clean$(RESET)\n"

clean-tools: ## Remove the tools in bin/tools.
	@rm -rf $(LOCALBIN)
	@printf "$(GREEN)✓ Tools removed$(RESET)\n"
