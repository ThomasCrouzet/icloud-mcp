PROJECT     := icloud-mcp
VERSION     ?= dev
DIST_DIR    := dist
BIN_DIR     := bin
INSTALL_DIR ?= $(HOME)/.local/bin
GO          ?= go
EVIDENCE_DIR ?=
BENCH_EVIDENCE_DIR ?=

# make release builds in the Go image of the Dockerfile build stage, pinned by
# digest, to make builds reproducible. The Dockerfile is the one source:
# Dependabot updates the digest there, and this line reads it.
# check-builder-image refuses an image without a sha256 digest.
GOLANG_IMAGE ?= $(shell awk '$$1 == "FROM" && $$3 == "AS" && $$4 == "build" { print $$2; exit }' Dockerfile)

# Release archives: linux/amd64, linux/arm64, darwin/arm64.
# All binaries are static (CGO_ENABLED=0), with build paths and debug data removed.
# CI also builds windows/amd64 to check compatibility, but does not package it.
# Binaries include the version through -X main.version=$(VERSION).
# To set the version, use: make build VERSION=v0.3.0.
# GitHub tag releases use release-all after CI passes.
# Local make release uses a Docker image with a fixed digest.
LDFLAGS  := -s -w -X main.version=$(VERSION)
BUILDFLAGS := -trimpath -buildvcs=false -ldflags='$(LDFLAGS)'
TARGETS  := linux/amd64 linux/arm64 darwin/arm64
RELEASE_FILES := LICENSE THIRD_PARTY_NOTICES.md

.PHONY: build check-builder-image check-release-version check-release-clean check-release-metadata check-release-candidates check-registry check-docs check-platforms check-workflows release release-binaries release-all release-package release-sbom install test protocol-evidence bench-smoke bench-full lint vet cover clean help

build: ## Build a local binary with the host toolchain. Include VERSION (default dev).
	@mkdir -p $(BIN_DIR)
	$(GO) build $(BUILDFLAGS) -o $(BIN_DIR)/$(PROJECT) ./cmd/$(PROJECT)

# release builds linux/arm64 in the fixed Go container.
# It does not need a host Go toolchain, and CONTRIBUTING.md and docs/testing.md
# name it as the container path, so it stays: it is the only archive path that
# a maintainer without a host Go toolchain can run.
# release-all uses the host toolchain to build each TARGETS pair.
# These pure-Go builds use CGO_ENABLED=0 and do not need Docker.
check-release-version:
	@if ! printf '%s\n' "$(VERSION)" | LC_ALL=C grep -Eq \
		'^v[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?$$'; then \
		echo "VERSION must be a release version (for example, v0.4.2)" >&2; \
		exit 1; \
	fi

check-release-clean:
	@git diff --quiet && git diff --cached --quiet && \
		test -z "$$(git ls-files --others --exclude-standard)" || { \
			echo "release requires a clean Git worktree" >&2; exit 1; \
		}

check-builder-image: ## Require a Go builder image pinned by digest in the Dockerfile build stage.
	@printf '%s\n' "$(GOLANG_IMAGE)" | LC_ALL=C grep -Eq \
		'^golang:[^@[:space:]]+@sha256:[0-9a-f]{64}$$' || { \
			echo "GOLANG_IMAGE must be golang:<tag>@sha256:<digest>, from the 'FROM ... AS build' line of the Dockerfile" >&2; \
			exit 1; \
		}

check-release-metadata: ## Validate server.json and the CHANGELOG.md section. No network.
	python3 scripts/check_release.py metadata

check-release-candidates: ## Self-test exact release candidate digest verification.
	python3 scripts/verify_release_candidates.py selftest
	python3 -m unittest scripts/test_verify_release_candidates.py

check-registry: ## Verify the published registry against server.json and the published checksums.
	python3 scripts/check_release.py registry --signed-platform darwin/arm64 \
		$(if $(REQUIRE_COSIGN),--require-cosign,)

check-docs: ## Check public documentation against source and itself, and test timing bounds. No network.
	python3 scripts/check_docs.py
	python3 -m unittest scripts/test_check_docs.py
	python3 scripts/check_test_timing.py .
	python3 -m unittest scripts/test_check_test_timing.py

check-platforms: ## Check platform claims against Makefile TARGETS and the CI matrix.
	python3 scripts/check_platforms.py
	python3 -m unittest scripts/test_check_platforms.py

# Use a fixed actionlint version so local make check-workflows and CI use the
# same version, like the golangci-lint pin below.
ACTIONLINT_VERSION := v1.7.12

check-workflows: ## Lint the workflows and guard the release checks: secrets, isolation, gates.
	$(GO) run github.com/rhysd/actionlint/cmd/actionlint@$(ACTIONLINT_VERSION) \
		.github/workflows/*.yml
	python3 scripts/check_release_workflow.py .
	python3 -m unittest scripts/test_check_release_workflow.py
	python3 -m unittest scripts/test_check_release.py
	python3 -m unittest scripts/test_sbom.py
	python3 -m unittest scripts/test_scripts_hygiene.py
	python3 -m unittest scripts/test_ci_paths.py
	python3 -m unittest scripts/test_live_evidence.py
	python3 scripts/test_benchmark_baseline.py
	python3 -m unittest scripts/test_mcpb.py scripts/test_helper_bundle.py
	python3 -m unittest scripts/test_package_release.py scripts/test_build_macos_helper.py

release: check-release-version check-release-clean check-builder-image ## Static linux/arm64 archive in the pinned Go image of the Dockerfile.
	@set -eu; \
		mkdir -p "$(DIST_DIR)"; \
		dist="$$(cd "$(DIST_DIR)" && pwd -P)"; \
		archive="$(PROJECT)-$(VERSION)-linux-arm64.tar.gz"; \
		checksums="$(PROJECT)-$(VERSION)-checksums.txt"; \
		for output in "$$archive" "$$checksums"; do \
			if [ -e "$$dist/$$output" ] || [ -L "$$dist/$$output" ]; then \
				echo "release output already exists: $$dist/$$output" >&2; \
				exit 1; \
			fi; \
		done; \
		stage="$$(mktemp -d "$$dist/.release-$(VERSION).XXXXXX")"; \
		cleanup_stage() { \
			status=$$?; \
			if [ "$$status" -eq 0 ]; then \
				if ! find "$$stage" -depth -delete; then \
					status=1; \
					echo "Release staging cleanup failed: $$stage" >&2; \
				fi; \
			else \
				echo "Release staging retained: $$stage" >&2; \
			fi; \
			exit "$$status"; \
		}; \
		trap cleanup_stage 0; \
		mkdir -p "$$stage/package"; \
		docker run --rm -v "$(CURDIR):/src" -v "$$stage:/out" -w /src \
			-e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=arm64 \
			$(GOLANG_IMAGE) \
			go build -trimpath -buildvcs=false -ldflags='$(LDFLAGS)' -o /out/$(PROJECT) ./cmd/$(PROJECT); \
		cp "$$stage/$(PROJECT)" "$$stage/package/$(PROJECT)"; \
		cp $(RELEASE_FILES) "$$stage/package/"; \
		COPYFILE_DISABLE=1 tar -czf "$$stage/$$archive" -C "$$stage/package" $(PROJECT) $(RELEASE_FILES); \
		(cd "$$stage" && shasum -a 256 "$$archive" >"$$checksums"); \
		ln "$$stage/$$archive" "$$dist/$$archive"; \
		ln "$$stage/$$checksums" "$$dist/$$checksums"

# release-binaries compiles TARGETS into BINARIES=DIR. release-all and the CI
# build job call it, so the build flags exist in one place.
release-binaries: check-release-version ## Cross-compile TARGETS into BINARIES=DIR.
	@test -n "$(BINARIES)" || { \
		echo "Set BINARIES to the output directory for $(PROJECT)-<os>-<arch>" >&2; \
		exit 1; \
	}
	bash scripts/build_release_binaries.sh "$(VERSION)" "$(BINARIES)"

release-all: check-release-version check-release-clean ## Cross-compile and package all TARGETS with the host toolchain.
	@set -eu; \
		mkdir -p "$(DIST_DIR)"; \
		stage="$$(mktemp -d "$(DIST_DIR)/.build-$(VERSION).XXXXXX")"; \
		cleanup_stage() { \
			status=$$?; \
			if [ "$$status" -eq 0 ]; then \
				if ! find "$$stage" -depth -delete; then \
					status=1; \
					echo "Build staging cleanup failed: $$stage" >&2; \
				fi; \
			else \
				echo "Build staging retained: $$stage" >&2; \
			fi; \
			exit "$$status"; \
		}; \
		trap cleanup_stage 0; \
		mkdir -p "$$stage/bin"; \
		$(MAKE) --no-print-directory release-binaries \
			VERSION="$(VERSION)" BINARIES="$$stage/bin" || exit 1; \
		bash scripts/package_release.sh "$(VERSION)" "$$stage/bin" "$(DIST_DIR)"

# release-package archives binaries that another step already built, for example
# the signed darwin binary from the release signing job. It keeps the archive
# layout and checksums order of release-all. It does not require a clean tree,
# because the binaries are downloaded build artifacts. HELPER=DIR names a
# directory that holds IcloudMcpHelper.app. The darwin archive then carries
# the app. release-all does not build the helper, so a local archive has none.
release-package: check-release-version ## Package prebuilt BINARIES=DIR (and optional HELPER=DIR) into archives and checksums.
	@test -n "$(BINARIES)" || { \
		echo "Set BINARIES to a directory of prebuilt $(PROJECT)-<os>-<arch> binaries" >&2; \
		exit 1; \
	}
	@mkdir -p "$(DIST_DIR)"
	bash scripts/package_release.sh "$(VERSION)" "$(BINARIES)" "$(DIST_DIR)" "$(HELPER)"

# Write the CycloneDX SBOM for VERSION with the pinned cyclonedx-gomod build.
# The release job installs that build from the Go module proxy. A local run
# needs SBOM_TOOL set to the same build, so the document matches the release.
# Install it with:
#   go install github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0
# The command refuses a tool that reports another version or module checksum.
release-sbom: check-release-version ## Write the SBOM with the pinned tool (SBOM_TOOL=path).
	@test -n "$(SBOM_TOOL)" || { \
		echo "Set SBOM_TOOL to a cyclonedx-gomod binary from the pinned module version" >&2; \
		exit 1; \
	}
	@mkdir -p "$(DIST_DIR)"
	python3 scripts/sbom.py build --tool "$(SBOM_TOOL)" --version "$(VERSION)" \
		--output "$(DIST_DIR)/$(PROJECT)-$(VERSION)-sbom.cdx.json"

install: build ## Build a host-compatible binary and copy it to INSTALL_DIR.
	mkdir -p $(INSTALL_DIR)
	cp $(BIN_DIR)/$(PROJECT) $(INSTALL_DIR)/$(PROJECT)
	@echo "Installed: $(INSTALL_DIR)/$(PROJECT)"

check: ## Run gofmt, vet, guards, race tests, protocol evidence, and coverage floors.
	bash scripts/check.sh

test: ## Run Go tests with race detection and coverage.
	$(GO) test ./... -race -cover

protocol-evidence: ## Run synthetic protocol scenarios. Set EVIDENCE_DIR to a new external directory.
	@test -n "$(EVIDENCE_DIR)" || { echo "Set EVIDENCE_DIR to a new directory outside the repository" >&2; exit 1; }
	python3 scripts/protocol_evidence.py --output "$(EVIDENCE_DIR)"

bench-smoke: ## Run one deterministic offline benchmark pass. Set BENCH_EVIDENCE_DIR outside the repository.
	@test -n "$(BENCH_EVIDENCE_DIR)" || { echo "Set BENCH_EVIDENCE_DIR to a new directory outside the repository" >&2; exit 1; }
	python3 scripts/test_benchmark_baseline.py
	python3 scripts/benchmark_baseline.py --mode smoke --evidence-dir "$(BENCH_EVIDENCE_DIR)"

bench-full: ## Record a bounded full offline benchmark baseline. Set BENCH_EVIDENCE_DIR outside the repository.
	@test -n "$(BENCH_EVIDENCE_DIR)" || { echo "Set BENCH_EVIDENCE_DIR to a new directory outside the repository" >&2; exit 1; }
	python3 scripts/test_benchmark_baseline.py
	python3 scripts/benchmark_baseline.py --mode full --evidence-dir "$(BENCH_EVIDENCE_DIR)"

cover: ## Run Go tests and create a coverage report for HTML display.
	@mkdir -p $(DIST_DIR)
	$(GO) test ./... -race -coverprofile=$(DIST_DIR)/coverage.out
	$(GO) tool cover -func=$(DIST_DIR)/coverage.out | tail -1
	@echo "HTML report: $(GO) tool cover -html=$(DIST_DIR)/coverage.out"

vet: ## Run go vet.
	$(GO) vet ./...

# Use a fixed golangci-lint version so local make lint and CI use the same version.
GOLANGCI_LINT_VERSION := v2.15.0

lint: vet ## Run go vet and a fixed golangci-lint version with go run.
	$(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run --timeout=5m ./...

clean: ## Move build artifacts to a recoverable backup under /tmp.
	@set -eu; \
		repository="$$(pwd -P)"; \
		user_home="$$(cd "$(HOME)" && pwd -P)"; \
		for path in "$(BIN_DIR)" "$(DIST_DIR)"; do \
			case "$$path" in ''|.|..|/) \
				echo "refusing unsafe build artifact path: $$path" >&2; \
				exit 1; \
			;; esac; \
			if [ -e "$$path" ] || [ -L "$$path" ]; then \
				if [ -d "$$path" ] && [ ! -L "$$path" ]; then \
					absolute="$$(cd "$$path" && pwd -P)"; \
				else \
					parent="$$(dirname "$$path")"; \
					name="$$(basename "$$path")"; \
					absolute="$$(cd "$$parent" && pwd -P)/$$name"; \
				fi; \
				case "$$repository/" in "$$absolute/"*) \
					echo "refusing build artifact path that contains the repository: $$absolute" >&2; \
					exit 1; \
				;; esac; \
				if [ "$$absolute" = "$$user_home" ]; then \
					echo "refusing to move the user home directory: $$absolute" >&2; \
					exit 1; \
				fi; \
			fi; \
		done; \
		backup=; moved=0; \
		report_backup() { \
			status=$$?; \
			if [ -n "$$backup" ]; then \
				echo "Build artifacts backup: $$backup"; \
			fi; \
			exit "$$status"; \
		}; \
		trap report_backup 0; \
		for item in "bin|$(BIN_DIR)" "dist|$(DIST_DIR)"; do \
			label=$${item%%|*}; path=$${item#*|}; \
			if [ ! -e "$$path" ] && [ ! -L "$$path" ]; then \
				continue; \
			fi; \
			if [ -z "$$backup" ]; then \
				backup="$$(mktemp -d /tmp/icloud-mcp-clean.XXXXXX)"; \
			fi; \
			mv "$$path" "$$backup/$$label"; \
			moved=1; \
		done; \
		if [ "$$moved" -eq 0 ]; then \
			echo "No build artifacts to back up."; \
		fi

help: ## Show this help.
	@grep -hE '^[a-zA-Z_-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'
