# ============================================================================
# Setup, dependencies, builds, local runs and API documentation.
# ============================================================================

.PHONY: setup setup-local hooks-install executors
.PHONY: deps deps-tidy
.PHONY: build build-api build-controlmanager build-monolith build-monolit build-cli build-release checksums
.PHONY: web web-deps test-web audit-web web-dev
.PHONY: run-api run-controlmanager run-monolith run-monolit run-cli
.PHONY: api-docs clean

##@ Development setup
setup: setup-local ## Alias for setup-local

setup-local: ## Prepare the local development environment (pass options via SETUP_ARGS)
	@./scripts/dev/setup-local.sh $(SETUP_ARGS)

hooks-install: ## Configure the repository Git hooks (.githooks)
	@git rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo "Not inside a Git repository." >&2; exit 1; }
	@test -x .githooks/pre-commit && test -x .githooks/commit-msg || { echo "Git hooks are missing or not executable." >&2; exit 1; }
	@git config --local core.hooksPath .githooks
	@echo "Git hooks configured: .githooks"

executors: ## Download the pinned executor builds (for runs on SSH hosts) into EXECUTOR_DIR
	@./scripts/dev/download-executors.sh "$(EXECUTOR_DIR)"

##@ Dependencies
deps: ## Download and verify Go modules
	$(GO) mod download
	$(GO) mod verify

deps-tidy: ## Reconcile go.mod and go.sum (modifies files)
	$(GO) mod tidy

##@ Web UI (needs Node 22.12 or later; ADR-105)
web-deps: node-check web/node_modules/.package-lock.json ## Install the web UI's locked dependencies

# Checked on every UI target: dependencies may have been installed by another Node.
.PHONY: node-check
node-check:
	@node -e 'const [a,b]=process.versions.node.split(".").map(Number); process.exit(a>22||(a===22&&b>=12)?0:1)' 2>/dev/null \
		|| { echo "The web UI needs Node 22.12 or later (see web/.nvmrc)." >&2; exit 1; }

web/node_modules/.package-lock.json: web/package.json web/package-lock.json | node-check
	cd web && $(NPM) ci

web: web-deps ## Build the web UI into web/dist, which the server embeds
	cd web && $(NPM) run build

test-web: web-deps ## Run the web UI tests
	cd web && $(NPM) test

audit-web: web-deps ## Fail on a known high or critical vulnerability in the UI's npm packages
	cd web && $(NPM) audit --audit-level=high

web-dev: web-deps ## Run the UI dev server, proxying /api to a running server
	cd web && $(NPM) run dev

##@ Build
build: build-api build-controlmanager build-monolith build-cli ## Build all binaries into BIN_DIR (default ./bin)

build-api: web ## Build the API server (bin/machinarchy-api)
	$(call go_build,api,machinarchy-api)

build-controlmanager: ## Build the control manager (bin/machinarchy-controlmanager)
	$(call go_build,controlmanager,machinarchy-controlmanager)

build-monolith: web ## Build the single-process monolith (bin/machinarchy-monolith)
	$(call go_build,monolith,machinarchy-monolith)
	@# Deprecated name, kept for one release (scripts and existing setups).
	@ln -sf machinarchy-monolith "$(BIN_DIR)/machinarchy-monolit"

build-monolit: build-monolith # Deprecated alias of build-monolith
	@echo "make build-monolit is deprecated; use make build-monolith" >&2

build-cli: ## Build the CLI (bin/machinarchy)
	$(call go_build,machinarchy,machinarchy)

# Target-specific variables are inherited by the prerequisites, so this
# reuses the build targets above with release flags and no recursive make.
build-release: BUILD_FLAGS := -buildvcs=true -trimpath
build-release: GO_LDFLAGS := -s -w $(BUILDINFO_LDFLAGS)
build-release: build ## Build all binaries with release flags (-trimpath, stripped)

checksums: build-release ## Release build plus BIN_DIR/checksums.txt (SHA-256, written only after every build succeeded)
	@./scripts/release/checksums.sh "$(BIN_DIR)"

##@ Run locally (loads ENV_FILE, default .env; extra arguments via ARGS="...")
run-api: ## Run the API server
	$(call run_with_env,./cmd/api)

run-controlmanager: ## Run the control manager
	$(call run_with_env,./cmd/controlmanager)

run-monolith: ## Run the monolith (API + control manager)
	$(call run_with_env,./cmd/monolith)

run-monolit: # Deprecated alias of run-monolith
	@echo "make run-monolit is deprecated; use make run-monolith" >&2
	$(call run_with_env,./cmd/monolith)

run-cli: ## Run the CLI, e.g. make run-cli ARGS="get hosts"
	$(call run_with_env,./cmd/machinarchy)

##@ API documentation
api-docs: ## Regenerate docs/api/swagger.{json,yaml} with swag
	$(call require_tool,$(SWAG),See docs/developer/prerequisites.md.)
	$(SWAG) init -g main.go -d cmd/api,internal/transport/http,internal/domain,internal/service,internal/platform/runtimeconfig,internal/secrets --parseInternal -o docs/api --outputTypes json,yaml

##@ Cleanup
clean: ## Remove build and coverage artifacts
	rm -rf "$(BIN_DIR)" "$(COVERAGE_FILE)" "$(COVERAGE_HTML)"
