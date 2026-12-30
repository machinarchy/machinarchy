# ============================================================================
# Code quality, tests, coverage and security checks.
# ============================================================================

.PHONY: fmt fmt-check tidy-check vet lint shellcheck test-hooks test-alerts
.PHONY: test test-short test-race test-postgres test-ha test-ha-short test-soak test-ssh-reliability coverage coverage-html bench smoke fuzz
.PHONY: gosec vuln security
.PHONY: verify verify-full ci build-cli-cross lint-workflows api-compat test-api-compat

##@ Code quality
fmt: ## Format Go source files
	$(GO) fmt ./...

fmt-check: ## Fail if any Go file needs gofmt
	@unformatted="$$(find . -type f -name '*.go' -not -path './.git/*' -not -path './vendor/*' -not -path './$(BIN_DIR)/*' -exec $(GOFMT) -l {} +)"; \
	if [ -n "$$unformatted" ]; then printf 'These Go files need gofmt (run make fmt):\n%s\n' "$$unformatted" >&2; exit 1; fi; \
	echo "Go formatting looks good."

tidy-check: ## Fail if go.mod/go.sum are not tidy or modules fail verification
	$(GO) mod verify
	$(GO) mod tidy -diff

vet: ## Run go vet
	$(GO) vet ./...

lint: ## Run golangci-lint (.golangci.yml; includes gosec and gofmt)
	$(call require_tool,$(GOLANGCI_LINT),See https://golangci-lint.run/welcome/install/.)
	$(GOLANGCI_LINT) run --timeout=5m ./...

shellcheck: ## Lint shell scripts under scripts/, site/, .claude/hooks/ and .githooks/
	$(call require_tool,$(SHELLCHECK),Install shellcheck from your package manager.)
	find scripts site .claude/hooks -type f -name '*.sh' -exec $(SHELLCHECK) {} +
	$(SHELLCHECK) .githooks/*

# The platforms release.yml publishes, built the way it builds them, so a change
# that breaks one fails its pull request and not the release.
CLI_PLATFORMS ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

build-cli-cross: ## Check that the CLI builds for every released platform (writes nothing)
	@for platform in $(CLI_PLATFORMS); do \
		echo "CLI for $$platform"; \
		CGO_ENABLED=0 GOOS=$${platform%/*} GOARCH=$${platform#*/} $(GO) build -trimpath -buildvcs=false -o /dev/null ./cmd/machinarchy || exit 1; \
	done

ACTIONLINT_VERSION ?= v1.7.12
ZIZMOR ?= zizmor

lint-workflows: ## Lint .github with actionlint and zizmor (.github/zizmor.yml)
	$(call require_tool,$(ZIZMOR),Install with: pipx install zizmor.)
	$(GO) run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION)
	$(ZIZMOR) --offline .github/

# Pinned; raise by hand. The Go module proxy's checksum database verifies it.
OASDIFF_VERSION ?= v1.46.0

api-compat: ## Fail if API clients of the last release would break (BASE, PR_TITLE; needs jq)
	OASDIFF_VERSION=$(OASDIFF_VERSION) ./scripts/api/check-compat.sh

##@ Testing
test-hooks: ## Test the Git and Claude Code hooks, the scripts in scripts/dev and the license notices (needs jq)
	bash scripts/dev/test-claude-guard.sh
	bash scripts/dev/test-claude-gofmt.sh
	bash scripts/dev/test-githooks.sh
	bash scripts/dev/test-rotate-changelog.sh
	bash scripts/dev/test-download-executors.sh
	bash scripts/release/third-party-notices_test.sh

test-api-compat: ## Test the API compatibility check (needs jq)
	OASDIFF_VERSION=$(OASDIFF_VERSION) bash scripts/api/test-check-compat.sh

# Pinned; raise by hand.
PROMETHEUS_IMAGE ?= prom/prometheus:v3.8.1@sha256:2b6f734e372c1b4717008f7d0a0152316aedd4d13ae17ef1e3268dbfaf68041b
PROMTOOL = docker run --rm --network none -v "$(CURDIR)/deployments/prometheus:/rules:ro" --entrypoint promtool $(PROMETHEUS_IMAGE)

test-alerts: ## Check and test the Prometheus rules with promtool (needs Docker)
	$(PROMTOOL) check rules /rules/machinarchy.rules.yml
	$(PROMTOOL) test rules /rules/machinarchy.rules_test.yml

test: ## Run all Go tests
	$(GO) test -count=1 ./...

test-short: ## Run Go tests in -short mode
	$(GO) test -short -count=1 ./...

test-race: ## Run Go tests with the race detector (requires CGO)
	@test "$$($(GO) env CGO_ENABLED)" = "1" || { echo "The race detector requires CGO_ENABLED=1 and a C toolchain." >&2; exit 1; }
	$(GO) test -race -count=1 ./...

test-postgres: ## Run PostgreSQL integration tests (needs MACHINARCHY_TEST_POSTGRES_URL or DATABASE_URL)
	bash scripts/db/test-postgres.sh

# database runs every scenario; nats and rabbitmq the delivery ones. CI runs one
# engine per job.
HA_ENGINES ?= database nats rabbitmq

test-ha: ## Run the multi-replica HA scenarios on HA_ENGINES (needs Docker and ../machinarchy-agent; takes about 25 minutes for all three)
	@for engine in $(HA_ENGINES); do \
		echo "HA delivery through $$engine"; \
		case "$$engine" in \
		database) MACHINARCHY_HA=1 $(GO) test -v -count=1 -timeout 40m ./test/ha/ || exit 1 ;; \
		nats|rabbitmq) MACHINARCHY_HA=1 MACHINARCHY_HA_ENGINE=$$engine $(GO) test -v -count=1 -timeout 30m ./test/ha/ \
			-run '^TestHighAvailability$$/^(baseline|gateways_share_agent_traffic|kill_a_Control_Manager_mid-Operation|partition_the_broker)$$' || exit 1 ;; \
		*) echo "Unknown HA engine '$$engine' (database, nats or rabbitmq)" >&2; exit 1 ;; \
		esac; \
	done

test-ha-short: ## Run the HA scenario of a pull request: kill a Control Manager during a run (needs Docker and ../machinarchy-agent; 3 to 5 minutes)
	MACHINARCHY_HA=1 $(GO) test -short -v -count=1 -timeout 15m ./test/ha/

# Owner-run before releases that touch leases, dispatch, the gateway or brokers.
# SOAK is the duration (at least 10m); not part of CI.
SOAK ?= 2h

test-soak: ## Run the leak soak on the HA topology for SOAK (default 2h; needs Docker and ../machinarchy-agent)
	MACHINARCHY_HA=1 MACHINARCHY_HA_SOAK=$(SOAK) $(GO) test -v -count=1 -timeout 3h -run '^TestSoak$$' ./test/ha/

test-ssh-reliability: ## Fail if under 99% of 1,000 SSH connections, 32 at once, work against a stock OpenSSH server (needs Docker)
	MACHINARCHY_SSH_RELIABILITY=1 $(GO) test -v -count=1 -timeout 20m ./test/sshreliability/

# CI narrows TEST_PKGS to run one shard of the packages per job.
TEST_PKGS ?= ./...

coverage: ## Run race tests and write COVERAGE_FILE (coverage.out); prints the total
	$(GO) test -race -count=1 -covermode=atomic -coverprofile="$(COVERAGE_FILE)" $(TEST_PKGS)
	@$(GO) tool cover -func="$(COVERAGE_FILE)" | tail -1

FUZZTIME ?= 30s
FUZZ_TARGETS := internal/domain:FuzzParseSelector internal/domain:FuzzGlobMatch \
	internal/domain:FuzzSanitizeOutput internal/domain:FuzzArgumentTemplates internal/domain/resource:FuzzParseOperationCursor internal/domain/resource:FuzzParseTimetable \
	internal/domain/resource:FuzzParseResourceID internal/domain/resource:FuzzParseConfigurationDocument internal/domain/importfile:FuzzParse pkg/netpolicy:FuzzParsePrefixes pkg/netpolicy:FuzzEmbeddedIPv4 \
	internal/cli/sanitize:FuzzClean internal/cli/sanitize:FuzzStream internal/cli/target:FuzzParse internal/cli/commands/hosts:FuzzParseHostImport \
	internal/cli/commands/hosts:FuzzParseSSHConfig internal/cli/commands/hosts:FuzzParseAnsible \
	internal/cli/group:FuzzNormalise internal/cli/profile:FuzzReadDocument internal/cli/api:FuzzNewError \
	internal/cli/api:FuzzDecodeResponse

fuzz: ## Run each fuzz target for FUZZTIME (default 30s)
	@for entry in $(FUZZ_TARGETS); do \
		pkg=$${entry%%:*}; target=$${entry##*:}; \
		echo "fuzz $$target ($$pkg)"; \
		$(GO) test -run=NONE -fuzz="^$$target$$" -fuzztime=$(FUZZTIME) ./$$pkg || exit 1; \
	done

coverage-html: coverage ## Render the coverage profile as COVERAGE_HTML (coverage.html)
	$(GO) tool cover -html="$(COVERAGE_FILE)" -o "$(COVERAGE_HTML)"
	@echo "Coverage report: $(COVERAGE_HTML)"

smoke: build ## Run the CLI end to end against a fresh monolith (scripts/smoke.sh)
	./scripts/smoke.sh

bench: ## Run Go benchmarks
	$(GO) test -run '^$$' -bench . -benchmem ./...

##@ Security
gosec: ## Run gosec on its own (lint already includes it)
	$(call require_tool,$(GOSEC),See https://github.com/securego/gosec.)
	$(GOSEC) -fmt=text ./...

vuln: ## govulncheck; fails on called vulnerabilities not accepted in scripts/security/govulncheck-allowlist.txt
	$(call require_tool,$(GOVULNCHECK),Install with: go install golang.org/x/vuln/cmd/govulncheck@latest)
	GOVULNCHECK=$(GOVULNCHECK) ./scripts/security/govulncheck.sh

security: gosec vuln ## Run gosec and govulncheck

##@ Verification
verify: fmt-check tidy-check vet lint test ## Standard local check before pushing

verify-full: fmt-check tidy-check vet lint test-race test-postgres security shellcheck test-hooks test-alerts ## Everything, incl. race, PostgreSQL and security

ci: verify security ## What CI runs: verify plus security
