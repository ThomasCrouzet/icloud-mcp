#!/usr/bin/env bash
# Reproduce the shared local and CI checks without publishing anything.
# Every script suite that the CI jobs run belongs to one of the make targets
# below, so a local pass covers the same script checks. CI-only checks remain
# golangci-lint, govulncheck, multi-architecture builds, fuzz smoke tests,
# gitleaks, and the registry and publication jobs.
set -euo pipefail

tmp="$(mktemp -d "${TMPDIR:-/tmp}/icloud-mcp-check.XXXXXX")"
trap 'rm -rf "$tmp"' EXIT

unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then
  echo "Unformatted files (run gofmt -w):" >&2
  echo "$unformatted" >&2
  exit 1
fi

go vet ./...
python3 scripts/security_guards.py .
make check-docs check-platforms check-workflows check-release-candidates check-release-metadata
go test ./... -race -coverprofile="$tmp/coverage.out" -covermode=atomic
python3 scripts/protocol_evidence.py --output "$tmp/protocol-evidence"
python3 scripts/protocol_evidence.py --merge-coverage "$tmp/coverage.out" \
  "$tmp/coverage.out" "$tmp/protocol-evidence/executable-coverage.out"
bash scripts/check_coverage.sh "$tmp/coverage.out"
