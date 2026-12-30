# SPDX-License-Identifier: Apache-2.0
# Copyright (C) 2026 The openccu-loom Authors.
#
# openccu-loom — developer makefile

SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c
.DEFAULT_GOAL := help

GO              ?= go
GOFUMPT         ?= gofumpt
GOIMPORTS       ?= goimports
GOLANGCI_LINT   ?= golangci-lint
GORELEASER      ?= goreleaser
GOVULNCHECK     ?= govulncheck
GOLICENSES      ?= go-licenses
GREMLINS        ?= gremlins

export CGO_ENABLED := 0

BIN_DIR   := bin
BIN_NAME  := openccu-loom
BIN       := $(BIN_DIR)/$(BIN_NAME)
MODULE    := github.com/SukramJ/openccu-loom
PKG_BUILD := $(MODULE)/internal/build

VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0)
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -s -w \
	-X $(PKG_BUILD).Version=$(VERSION) \
	-X $(PKG_BUILD).Commit=$(COMMIT) \
	-X $(PKG_BUILD).BuildDate=$(BUILD_DATE)

GO_BUILD_FLAGS := -trimpath -ldflags="$(LDFLAGS)"

# Per-package ceiling for `go test`. Passed explicitly rather than inherited
# from Go's 10-minute default, because the default is neither argued nor
# visible at the point of failure.
#
# What it is sized against — the slowest package in the module, measured:
#
#   cmd/openccu-loom          210 s on a GitHub ubuntu-latest runner (-race),
#                             ~500 s on a loaded 4-core developer box (-race)
#   internal/store/matterendpoint  101 s / internal/central/adapter  84 s (CI)
#
# The developer box is the binding case, not CI: at ~500 s it sat at 83 % of
# the 600 s default, so an ordinary background load was enough to trip a suite
# that is entirely healthy. 20 minutes is 2.4x that worst observation (5.7x the
# CI figure) — a runner would have to be more than twice as slow as the slowest
# machine this has ever been measured on before a passing suite goes red.
#
# It is deliberately finite. A wedged test does not get slower, it stops, so
# any ceiling catches it; the only question is how much CI time it burns first.
#
# WHEN THIS TRIPS, DO NOT RAISE IT REFLEXIVELY. `go test` prints a full
# goroutine dump on timeout and names whichever test happened to be *running*,
# which is usually not the culprit: a wedged broker shutdown
# in a cleanup once presented for weeks as "some unrelated test hangs". Read the
# dump: a goroutine parked for minutes on a lock or a channel is a deadlock and
# the number is not the problem. Raising the ceiling is only ever correct when
# the dump shows every goroutine still making progress, and then the new value
# needs the same derivation this one has.
GO_TEST_TIMEOUT ?= 20m

.PHONY: help
help: ## show this help
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z_-]+:.*## / {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

# Lint tool versions, pinned to match the GOFUMPT_VERSION /
# GOLANGCI_LINT_VERSION set in .github/workflows/ci.yml. A local gate is only
# usable if it reports what CI reports, so the two lists must be bumped
# together — raise both, run `make lint`, and fix or justify whatever the new
# release finds in the same change.
#
# These were on @latest here while CI was pinned, which is worse than either
# alone: a clean `make fmt-check` locally said nothing about the gate, and
# gofumpt is a formatter, so the two versions disagree about how to wrap
# untouched code and CI reds on a diff that did not cause it.
#
# goimports, goose, govulncheck, go-licenses and gremlins stay on @latest,
# matching ci.yml: none of them is a formatter, and for govulncheck and
# go-licenses a floating answer is the point (see the security job).
GOFUMPT_VERSION       ?= v0.12.0
GOLANGCI_LINT_VERSION ?= v2.16.0

# Pinned because the release workflow runs it (make sbom): what a release
# ships must not depend on what was published that morning.
CYCLONEDX_GOMOD_VERSION ?= v1.12.0

.PHONY: setup
setup: ## install developer tooling and the pre-commit hook
	$(GO) install mvdan.cc/gofumpt@$(GOFUMPT_VERSION)
	$(GO) install golang.org/x/tools/cmd/goimports@latest
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	$(GO) install github.com/pressly/goose/v3/cmd/goose@latest
	$(GO) install golang.org/x/vuln/cmd/govulncheck@latest
	$(GO) install github.com/google/go-licenses@latest
	$(GO) install github.com/go-gremlins/gremlins/cmd/gremlins@latest
	@if [ -d .git ]; then \
		install -m 0755 script/git/pre-commit .git/hooks/pre-commit 2>/dev/null || \
			echo "note: script/git/pre-commit not present yet (Phase 0)"; \
	fi

UI_DIR := assets/ui
UI_DIST := internal/north/ui/spa_dist

LOGO_SRC      := assets/logo
LOGO_PNG_DIR  := $(LOGO_SRC)/png
LOGO_SPA_DST  := $(UI_DIR)/public
LOGO_HTMX_DST := internal/north/ui/assets/logo
FAVICON_SIZES := 16 32 48 64 192 512

.PHONY: assets-logo-png
assets-logo-png: ## regenerate PNGs from assets/logo/*.svg (needs rsvg-convert)
	@command -v rsvg-convert >/dev/null 2>&1 || { \
		echo "rsvg-convert not found — install with: brew install librsvg"; exit 1; \
	}
	@mkdir -p $(LOGO_PNG_DIR)
	@for s in $(FAVICON_SIZES); do \
		rsvg-convert --width=$$s --height=$$s $(LOGO_SRC)/favicon.svg \
			-o $(LOGO_PNG_DIR)/favicon-$$s.png; \
	done
	@rsvg-convert --width=180 --height=180 $(LOGO_SRC)/favicon.svg \
		-o $(LOGO_PNG_DIR)/apple-touch-icon-180.png
	@rsvg-convert --width=256 --height=256 $(LOGO_SRC)/mark-loom.svg \
		-o $(LOGO_PNG_DIR)/mark-loom-256.png
	@rsvg-convert --width=512 --height=512 $(LOGO_SRC)/mark-loom.svg \
		-o $(LOGO_PNG_DIR)/mark-loom-512.png
	@rsvg-convert --width=400 $(LOGO_SRC)/wordmark.svg \
		-o $(LOGO_PNG_DIR)/wordmark-400.png
	@rsvg-convert --width=1200 $(LOGO_SRC)/wordmark.svg \
		-o $(LOGO_PNG_DIR)/wordmark-1200.png

.PHONY: assets-sync
assets-sync: assets-logo-png ## mirror assets/logo/ into SPA public/ and HTMX embed dir
	@mkdir -p $(LOGO_SPA_DST) $(LOGO_HTMX_DST)
	@cp $(LOGO_SRC)/favicon.svg \
	    $(LOGO_SRC)/mark-loom.svg \
	    $(LOGO_SRC)/mark-loom-mono.svg \
	    $(LOGO_SRC)/mark-loom-inverse.svg \
	    $(LOGO_SRC)/wordmark.svg \
	    $(LOGO_SRC)/wordmark-mono.svg \
	    $(LOGO_SRC)/wordmark-inverse.svg \
	    $(LOGO_SRC)/manifest.webmanifest \
	    $(LOGO_SPA_DST)/
	@cp $(LOGO_PNG_DIR)/favicon-16.png \
	    $(LOGO_PNG_DIR)/favicon-32.png \
	    $(LOGO_PNG_DIR)/favicon-192.png \
	    $(LOGO_PNG_DIR)/favicon-512.png \
	    $(LOGO_PNG_DIR)/apple-touch-icon-180.png \
	    $(LOGO_PNG_DIR)/mark-loom-512.png \
	    $(LOGO_SPA_DST)/
	@cp $(LOGO_SRC)/favicon.svg \
	    $(LOGO_SRC)/mark-loom.svg \
	    $(LOGO_SRC)/mark-loom-mono.svg \
	    $(LOGO_SRC)/wordmark.svg \
	    $(LOGO_SRC)/wordmark-mono.svg \
	    $(LOGO_SRC)/manifest.webmanifest \
	    $(LOGO_HTMX_DST)/
	@cp $(LOGO_PNG_DIR)/favicon-16.png \
	    $(LOGO_PNG_DIR)/favicon-32.png \
	    $(LOGO_PNG_DIR)/favicon-192.png \
	    $(LOGO_PNG_DIR)/favicon-512.png \
	    $(LOGO_PNG_DIR)/apple-touch-icon-180.png \
	    $(LOGO_HTMX_DST)/
	@echo "synced logo assets → $(LOGO_SPA_DST)/ + $(LOGO_HTMX_DST)/"

.PHONY: ui-install
ui-install: ## install Svelte SPA dependencies (needs npm)
	cd $(UI_DIR) && npm install

.PHONY: ui-dev
ui-dev: ## run the Vite dev server (proxies /api to :8119)
	cd $(UI_DIR) && npm run dev

.PHONY: ui-build
ui-build: ## build the Svelte SPA into internal/north/ui/spa_dist/
	cd $(UI_DIR) && npm run build
	@touch $(UI_DIST)/.gitkeep

.PHONY: ui-check
ui-check: ## type-check the Svelte SPA
	cd $(UI_DIR) && npm run check

.PHONY: ui-types
ui-types: ## regenerate src/lib/api/types.generated.ts from assets/openapi.yaml
	cd $(UI_DIR) && npm run gen:types

.PHONY: build
build: ## build the daemon binary into ./bin/ (embeds current spa_dist/)
	mkdir -p $(BIN_DIR)
	$(GO) build $(GO_BUILD_FLAGS) -o $(BIN) ./cmd/openccu-loom
	$(GO) build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/openccu-loom-remote ./cmd/openccu-loom-remote

.PHONY: dist
dist: ui-build build ## full build: compile SPA first, then daemon

.PHONY: build-all
build-all: ## build all binaries in ./cmd/* into ./bin/
	mkdir -p $(BIN_DIR)
	@for cmd in $$(ls cmd 2>/dev/null); do \
		echo "-> build $$cmd"; \
		$(GO) build $(GO_BUILD_FLAGS) -o $(BIN_DIR)/$$cmd ./cmd/$$cmd; \
	done

.PHONY: test
test: ## run unit + contract tests
	$(GO) test -timeout=$(GO_TEST_TIMEOUT) ./...

.PHONY: race
race: ## run unit + contract tests with -race + -count=1 (CGO=1 — test-only, prod build stays CGO=0)
	CGO_ENABLED=1 $(GO) test -race -count=1 -timeout=$(GO_TEST_TIMEOUT) ./...

.PHONY: contract
contract: ## run contract tests only
	@if [ -d tests/contract ]; then \
		$(GO) test -timeout=$(GO_TEST_TIMEOUT) ./tests/contract/...; \
	else \
		echo "contract tests not implemented yet (Phase 2+)"; \
	fi

.PHONY: wire-snapshots
wire-snapshots: ## regenerate Custom-DP wire snapshots (golden JSON baselines for setter wire calls)
	$(GO) test -tags=snapshot_gen ./tests/contract/wire_snapshots/

.PHONY: wire-reference
wire-reference: ## regenerate aiohomematic reference wire snapshots (requires aiohomematic on PATH or in sibling venv)
	python3 script/aiohomematic_wire_snapshots.py

.PHONY: wire-compare
wire-compare: ## compare Go wire calls against aiohomematic reference (compares every registered setter with its reference)
	$(GO) test -tags=wire_reference ./tests/contract/wire_snapshots/ -run TestReferenceCompare -v

.PHONY: scenarios
scenarios: ## replay the Matter behaviour corpus (notes/parity/matter/scenarios) against a live go-fabric bridge
	$(GO) test -count=1 -timeout=300s ./tests/scenario/ -v

.PHONY: scenarios-regen-sidecars
scenarios-regen-sidecars: ## regenerate matter.js-canonical reference sidecars for every scenario (needs ../matter.js npm-installed)
	node notes/parity/matter/scenarios/_record.ts

.PHONY: integration
integration: ## run godevccu + Mosquitto integration tests (slow; Mosquitto needs Docker)
	@if [ -d tests/integration ]; then \
		$(GO) test -tags=integration ./tests/integration/...; \
	else \
		echo "integration tests not implemented yet (Phase 3+)"; \
	fi

.PHONY: e2e
e2e: build-all ## run black-box E2E tests against ./bin/openccu-loom + ./bin/hmcli (see notes/testplans/e2e-testplan.md)
	@if [ -d tests/e2e ]; then \
		$(GO) test -tags=e2e -timeout=480s ./tests/e2e/...; \
	else \
		echo "e2e tests not implemented yet"; \
	fi

.PHONY: e2e-dist
e2e-dist: ui-build build-all ## build SPA + binaries, then run E2E (CI uses this target)
	$(GO) test -tags=e2e -timeout=480s ./tests/e2e/...

.PHONY: chiptool-test
chiptool-test: build ## run the chip-tool capability suite against ./bin/openccu-loom + a local chip-tool (skip when chip-tool is not installed)
	@if [ -d tests/chiptool ]; then \
		$(GO) test -tags=chiptool -timeout=600s -v ./tests/chiptool/...; \
	else \
		echo "chiptool tests not present"; \
	fi

MATTER_SMOKE_COMPOSE := compose/matter-smoke.yml
MATTER_SMOKE_LOG     := tmp/matter-smoke.log

.PHONY: matter-smoke
matter-smoke: ## run chip-tool PASE smoke against the Matter bridge (Linux host only; ~2.5 GiB image pull on first run)
	@if [ "$$(uname -s)" != "Linux" ]; then \
		echo "matter-smoke requires a Linux host (Docker Desktop does not bridge multicast)."; \
		echo "See notes/contributor/matter-smoke.md for VM/CI alternatives."; \
		exit 1; \
	fi
	@mkdir -p tmp
	@echo "→ bringing up openccu-loom + chip-tool"
	docker compose -f $(MATTER_SMOKE_COMPOSE) up -d --build --wait
	@echo "→ waiting for the Matter bridge listener (matter.bridge.up marker)"
	@ok=0; for i in $$(seq 1 30); do \
		if docker compose -f $(MATTER_SMOKE_COMPOSE) logs openccu-loom 2>/dev/null | grep -q "matter.bridge.up"; then ok=1; break; fi; \
		sleep 2; \
	done; \
	if [ "$$ok" -ne 1 ]; then \
		echo "FAIL: Matter bridge did not log matter.bridge.up within 60s"; \
		docker compose -f $(MATTER_SMOKE_COMPOSE) logs openccu-loom | tail -80; \
		docker compose -f $(MATTER_SMOKE_COMPOSE) down -v; \
		exit 1; \
	fi
	@echo "→ executing chip-tool pairing already-discovered (PASE)"
	@# Absolute path: the chip-cert-bins image ships its binaries as
	@# /root symlinks without putting them on PATH, and docker exec
	@# does not search the working directory for bare command names.
	@# ::1 not 127.0.0.1: the chip-cert-bins chip-tool is an ipv6only
	@# build and rejects IPv4 literals with INVALID_ARGUMENT.
	@docker compose -f $(MATTER_SMOKE_COMPOSE) exec -T chip-tool \
		/root/chip-tool pairing already-discovered \
			0x1234 20202021 ::1 5540 \
			--bypass-attestation-verifier true \
			--pase-only true \
		2>&1 | tee $(MATTER_SMOKE_LOG)
	@echo "→ asserting on Pairing Success marker"
	@grep -q "Pairing Success" $(MATTER_SMOKE_LOG) \
		|| { echo "FAIL: chip-tool did not report Pairing Success"; \
		     docker compose -f $(MATTER_SMOKE_COMPOSE) logs openccu-loom | tail -80; \
		     docker compose -f $(MATTER_SMOKE_COMPOSE) down -v; exit 1; }
	@echo "→ tearing down compose stack"
	docker compose -f $(MATTER_SMOKE_COMPOSE) down -v
	@echo "matter-smoke: PASS (log retained in $(MATTER_SMOKE_LOG))"

.PHONY: matter-smoke-down
matter-smoke-down: ## tear down the matter-smoke compose stack (use after a failed run)
	docker compose -f $(MATTER_SMOKE_COMPOSE) down -v

.PHONY: snapshot-go
snapshot-go: ## dump openccu-loom's model snapshot against godevccu (~80k DPs)
	@$(GO) test -tags=integration -timeout=300s \
		-run TestModelSnapshotDumpAgainstGodevccu ./tests/integration/...
	@echo "→ tests/integration/testdata/model_snapshot_openccu-loom.json"

.PHONY: snapshot-py
snapshot-py: ## dump aiohomematic's model snapshot against godevccu (~8k DPs; builds the go.mod-pinned godevccu)
	@python3 script/aiohomematic_snapshot.py
	@echo "→ tests/integration/testdata/model_snapshot_aiohomematic.json"

.PHONY: snapshot-diff
snapshot-diff: ## compare both stack snapshots; exit 0 = full intersection parity
	@if [ ! -f tests/integration/testdata/model_snapshot_openccu-loom.json ]; then \
		echo "missing go snapshot — run 'make snapshot-go' first"; exit 2; \
	fi
	@if [ ! -f tests/integration/testdata/model_snapshot_aiohomematic.json ]; then \
		echo "missing py snapshot — run 'make snapshot-py' first"; exit 2; \
	fi
	# The drift check owns the verdict, not the diff. model_snapshot_diff.py
	# exits 1 on *any* drift, and .SHELLFLAGS sets pipefail, so its status
	# would decide the pipeline and silently override every tolerance
	# baseline in model_snapshot_drift_check.py — a run inside the accepted
	# baselines still failed. Swallow the diff's status so the check's own
	# exit code is the one that counts.
	@{ python3 script/model_snapshot_diff.py || true; } | python3 script/model_snapshot_drift_check.py

.PHONY: snapshot
snapshot: snapshot-go snapshot-py snapshot-diff ## full snapshot-verification pipeline (both snapshots + diff)
	@echo "snapshot verification complete"

.PHONY: routing-key-parity
routing-key-parity: ## verify aiohomematic == the Go-pinned routing-key golden fixtures (closes the manual-copy drift gap)
	@python3 script/routing_key_parity.py

.PHONY: bench
bench: ## run benchmarks (requires -tags=bench)
	@if [ -d tests/bench ]; then \
		$(GO) test -tags=bench -bench=. -benchmem -benchtime=1s ./tests/bench/...; \
	else \
		echo "benchmarks not implemented yet (Phase 10)"; \
	fi

.PHONY: bench-gate
bench-gate: ## enforce ADR 0007's payload-build ratchet (min-of-N ns/op vs. a ceiling)
	@./script/bench_gate.sh

# Packages whose own test suite is fast enough that mutating them is cheap:
# gremlins re-runs the package's tests once per mutant, so the cost is
# (mutants x baseline test time). internal/central belongs here despite its
# weight — its suite runs in ~0.1s — and it is where the most expensive defect
# this project shipped lived (a collaborator seam no production path called).
MUTATION_PKGS ?= ./internal/parameter/ ./internal/payload/ ./internal/routingkey/ ./internal/central/ ./pkg/hmtypes/ ./pkg/hmenum/

# Packages where the defect classes are, but whose suites are slow enough
# (~8s baseline each) that the run time is unknown until measured. They run as
# their own nightly job so a long run cannot crowd out the cheap set above.
# Once a nightly has reported an actual score for these, set a floor for them
# in .gremlins.yaml rather than leaving the threshold at 0.
MUTATION_PKGS_HEAVY ?= ./internal/alarm/ ./internal/north/mqtt/

.PHONY: mutation
mutation: ## run mutation testing (gremlins) on the cheap core packages — report-only
	@for p in $(MUTATION_PKGS); do \
		echo "-> gremlins unleash $$p"; \
		$(GREMLINS) unleash "$$p" || true; \
	done

.PHONY: mutation-heavy
mutation-heavy: ## run mutation testing on the slow defect-prone packages — report-only, measures run time
	@for p in $(MUTATION_PKGS_HEAVY); do \
		echo "-> gremlins unleash $$p"; \
		$(GREMLINS) unleash "$$p" || true; \
	done

# Fuzz smoke budget. Iteration-based (`<n>x`) on purpose: a wall-clock
# budget (`5s`) makes go's fuzzing coordinator cancel mid-execution on a
# CPU-starved CI runner and report a spurious "context deadline exceeded"
# failure. A fixed execution count is immune to runner load — it just takes
# a little longer — while still replaying the full seed corpus and exploring
# new inputs. Override for a deeper nightly run, e.g. FUZZTIME=2000000x.
FUZZTIME     ?= 100000x
FUZZ_TIMEOUT ?= 120s

.PHONY: fuzz
fuzz: ## run each fuzz target for $(FUZZTIME) executions as a smoke test
	@# `go list` prints nothing and exits 1 when ANY pattern misses, so a stale
	@# pattern turns this loop into a no-op that still reports success. Capture
	@# the list, fail on a bad pattern, and fail again on an empty result — the
	@# Matter im/tlv patterns rotted here unnoticed when that stack moved out.
	@pkgs=$$($(GO) list ./internal/model/group ./internal/client/backends ./internal/central/adapter) || exit 1; \
	if [ -z "$$pkgs" ]; then echo "fuzz: no packages matched — the pattern list is stale"; exit 1; fi; \
	for pkg in $$pkgs; do \
		for fn in $$($(GO) test -list 'Fuzz.*' $$pkg 2>/dev/null | grep '^Fuzz'); do \
			echo "-> fuzz $$pkg :: $$fn ($(FUZZTIME))"; \
			$(GO) test $$pkg -fuzz=^$${fn}$$ -fuzztime=$(FUZZTIME) -timeout=$(FUZZ_TIMEOUT) -run=^$$ || exit 1; \
		done; \
	done

COVERAGE_OUT       ?= coverage.out
COVERAGE_THRESHOLD ?= 88

.PHONY: coverage
coverage: ## run unit + contract + integration tests with coverage profile -> $(COVERAGE_OUT) (CGO=1, atomic mode)
	# -coverpkg=./... attributes coverage across package boundaries, so a
	# package exercised mainly through another package's (or the integration
	# suite's) tests is credited. Without it the per-package tier gate only
	# sees each package's self-coverage and understates the real numbers.
	CGO_ENABLED=1 $(GO) test -tags=integration -timeout=$(GO_TEST_TIMEOUT) -covermode=atomic -coverpkg=./... -coverprofile=$(COVERAGE_OUT) ./...
	@$(GO) tool cover -func=$(COVERAGE_OUT) | tail -1

# Note: `-race` is intentionally off when combined with `-tags=integration`
# because the daemon's reload_test.go has pre-existing race conditions that
# surface only under stress from the wider integration test surface. Use
# `make coverage-unit` (which still runs -race) for race-detector coverage
# on the unit+contract subset, and `make race` for the full -race sweep.

.PHONY: coverage-unit
coverage-unit: ## same as coverage but unit + contract only (no integration tag) — useful in lightweight CI; runs with -race
	CGO_ENABLED=1 $(GO) test -race -timeout=$(GO_TEST_TIMEOUT) -covermode=atomic -coverprofile=$(COVERAGE_OUT) ./...
	@$(GO) tool cover -func=$(COVERAGE_OUT) | tail -1

.PHONY: coverage-html
coverage-html: coverage ## render HTML report from $(COVERAGE_OUT)
	$(GO) tool cover -html=$(COVERAGE_OUT) -o coverage.html
	@echo "wrote coverage.html"

.PHONY: coverage-check
coverage-check: ## fail when total coverage drops below $(COVERAGE_THRESHOLD)
	@./script/coverage_threshold.sh $(COVERAGE_THRESHOLD) $(COVERAGE_OUT)

.PHONY: coverage-check-per-package
coverage-check-per-package: ## fail when any package drops below its tier threshold
	@./script/coverage_per_package.sh $(COVERAGE_OUT)

.PHONY: lint
lint: ## run golangci-lint
	$(GOLANGCI_LINT) run ./...

.PHONY: vuln
vuln: ## scan dependencies + reachable code for known vulnerabilities (govulncheck)
	$(GOVULNCHECK) ./...

.PHONY: licenses
licenses: ## fail on copyleft dependency licenses (GPL/AGPL/LGPL forbidden; MPL = reciprocal)
	$(GOLICENSES) check ./... --disallowed_types=forbidden,restricted,reciprocal

.PHONY: tidy-check
tidy-check: ## verify go.mod/go.sum are tidy + module checksums (CI gate)
	$(GO) mod verify
	$(GO) mod tidy
	@git diff --exit-code go.mod go.sum || { echo "go.mod/go.sum not tidy — run 'make tidy'"; exit 1; }

.PHONY: secrets
secrets: ## scan the repo for committed secrets (gitleaks; allowlist in .gitleaks.toml)
	$(GO) run github.com/zricethezav/gitleaks/v8@latest detect --no-banner --redact -c .gitleaks.toml

.PHONY: sbom
sbom: ## generate the merged CycloneDX SBOM (Go + npm) -> sbom.json + the internal/sbom embed
	$(GO) run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@$(CYCLONEDX_GOMOD_VERSION) app -json -output sbom-go.json -main ./cmd/openccu-loom .
	cd assets/ui && npm sbom --sbom-format cyclonedx > ../../sbom-npm.json
	python3 script/merge_sbom.py sbom-go.json sbom-npm.json internal/sbom/gen/sbom.cdx.json.gz sbom.json
	rm -f sbom-go.json sbom-npm.json

.PHONY: fieldalign
fieldalign: ## report sub-optimal struct field alignment (advisory, ~900 hits — not a gate)
	@$(GO) run golang.org/x/tools/go/analysis/passes/fieldalignment/cmd/fieldalignment@latest ./... || true

.PHONY: nilcheck
nilcheck: ## run Uber nilaway nil-flow analysis (advisory, noisy — not a gate)
	@$(GO) run go.uber.org/nilaway/cmd/nilaway@latest ./... || true

.PHONY: deadcode-xtools
deadcode-xtools: ## cross-check dead code via golang.org/x/tools/cmd/deadcode (advisory)
	@$(GO) run golang.org/x/tools/cmd/deadcode@latest ./... || true

.PHONY: openapi-lint
openapi-lint: ## lint assets/openapi.yaml with vacuum (advisory; ruleset in .vacuum.yaml)
	@$(GO) run github.com/daveshanley/vacuum@latest lint -r .vacuum.yaml assets/openapi.yaml || true

.PHONY: deadlock-test
deadlock-test: ## run tests with go-deadlock lock-order detection (syncx-migrated packages)
	CGO_ENABLED=1 $(GO) test -tags deadlock -race -count=1 -timeout=$(GO_TEST_TIMEOUT) ./internal/central/coordinators/...

.PHONY: fmt
fmt: ## run gofumpt + goimports
	$(GOFUMPT) -l -w .
	$(GOIMPORTS) -w -local $(MODULE) .

.PHONY: fmt-check
fmt-check: ## verify formatting (CI)
	@diff=$$($(GOFUMPT) -l .); \
	if [ -n "$$diff" ]; then \
		echo "gofumpt: the following files are not formatted:"; \
		echo "$$diff"; \
		exit 1; \
	fi

.PHONY: tidy
tidy: ## sync go.mod / go.sum
	$(GO) mod tidy

.PHONY: reachability
reachability: ## run dead-code reachability analysis → notes/parity/dead-code-inventory.json
	$(GO) run ./script/reachability

.PHONY: qa-pillars
qa-pillars: reachability wire-compare ## run all four structural-parity pillars locally (E2E needs 'make e2e' separately)
	$(GO) test -timeout=$(GO_TEST_TIMEOUT) ./tests/contract/wiring_pins/...
	@echo "All local pillars passed. Run 'make e2e' separately (requires build tag + binaries)."

.PHONY: spectext-check
spectext-check: ## compare the tracked text with the Matter specification (MATTER_SPEC_TEXT names its text files)
	@test -n "$$MATTER_SPEC_TEXT" || { echo "MATTER_SPEC_TEXT names no directory" >&2; exit 1; }
	$(GO) test -count=1 -timeout=$(GO_TEST_TIMEOUT) -run 'TestSpecificationText' ./script/headercheck

.PHONY: vet
vet: ## go vet
	$(GO) vet ./...

.PHONY: pre-commit
pre-commit: ## run the pre-commit hook against the current working tree (no commit)
	@./script/git/pre-commit

.PHONY: bump-ccudata
bump-ccudata: ## bump the go-openccu-data data-artifact module to its latest tag
	go get sukramj.dev/go-openccu-data@latest && go mod tidy
	@echo "-- data artifact bumped; run 'make test' to validate --"

.PHONY: sync-matter-schema
sync-matter-schema: ## refresh the pinned matter.js schema snapshot from the go-fabric module
	# The extractor and the generator live in go-fabric, next to the schema
	# package they feed; regenerating the extract is a step in that repo.
	# What this repo keeps is a pin: one copy of the bytes the Matter stack
	# was built from, so an upstream schema change cannot arrive unreviewed
	# inside a dependency bump. TestMatterSchemaSnapshotInSync fails until
	# this target is run, which is the point — it forces the change into a
	# diff someone reads.
	install -m 0644 \
		"$$($(GO) list -m -f '{{.Dir}}' thingfabric.dev/go-fabric)/parity/schema.json" \
		notes/parity/matter/matter-schema-snapshot.json
	@echo "-- schema pin refreshed from the go-fabric module; review the diff before committing --"

.PHONY: export-schemas
export-schemas: ## emit assets/schemas/{enums,types}.json for external-language codegen
	$(GO) run ./script/export_schemas.go
	$(MAKE) generate-schema-digest

.PHONY: generate-schema-digest
generate-schema-digest: ## regenerate the contract digest constant from the schema assets
	$(GO) run ./script/generate_schema_digest.go

.PHONY: generate
generate: ## run all code generators
	$(GO) generate ./...
	$(MAKE) export-schemas
	$(MAKE) ui-types
	$(MAKE) docs-reference

.PHONY: docs-reference
docs-reference: ## regenerate docs/reference/{configuration,websocket,rest}.md from the config schema, wsapi.json and openapi.yaml
	$(GO) run ./script/gen_docs_reference.go

.PHONY: third-party-licenses
third-party-licenses: ## regenerate licenses/THIRD-PARTY-LICENSES.txt from the linked Go modules and the bundled npm packages (needs assets/ui/node_modules)
	$(GO) run ./script/gen_third_party_licenses.go

.PHONY: docker
docker: ## build the amd64 Docker image (requires buildx)
	@if [ ! -f Dockerfile ]; then \
		echo "Dockerfile not present yet (Phase 0 follow-up)"; exit 1; \
	fi
	docker buildx build \
		--platform=linux/amd64 \
		--build-arg VERSION=$(VERSION) \
		--build-arg COMMIT=$(COMMIT) \
		--build-arg BUILD_DATE=$(BUILD_DATE) \
		-t openccu-loom:$(VERSION) .

.PHONY: release
release: ## goreleaser snapshot (local test build)
	@if [ ! -f .goreleaser.yaml ]; then \
		echo ".goreleaser.yaml not present yet (Phase 0 follow-up)"; exit 1; \
	fi
	$(GORELEASER) release --snapshot --clean

.PHONY: ccu-addon
ccu-addon: ui-build ## package the CCU/OpenCCU add-on tarball into dist/
	script/build_ccu_addon.sh $(VERSION)

.PHONY: ha-addon
ha-addon: ## build the Home Assistant add-on image for the host arch (smoke build)
	script/build_ha_addon.sh $(VERSION)

.PHONY: clean
clean: ## remove build artefacts
	rm -rf $(BIN_DIR) dist/ coverage/

.PHONY: version
version: build ## print the embedded version info
	$(BIN) version
