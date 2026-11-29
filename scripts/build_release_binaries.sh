#!/usr/bin/env bash
# Build the release binaries for every published platform.
#
# Usage: build_release_binaries.sh VERSION BINARIES_DIR
#
# The script owns the build flags, so the local release target and the CI build
# job compile the same bytes. It needs Go and no network, and it writes only to
# BINARIES_DIR, which the caller creates and owns.
set -euo pipefail

die() {
	echo "$1" >&2
	exit 1
}

[ "$#" -eq 2 ] || die "usage: build_release_binaries.sh VERSION BINARIES_DIR"
version="$1"
out="$2"

printf '%s\n' "$version" \
	| LC_ALL=C grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?$' \
	|| die "VERSION must be a release version (for example, v0.4.2)"
[ -d cmd/icloud-mcp ] || die "run this script from the repository root"
[ -n "$out" ] || die "BINARIES_DIR is empty"

mkdir -p "$out"
for target in linux/amd64 linux/arm64 darwin/arm64; do
	os="${target%/*}"
	arch="${target#*/}"
	echo "Building $target"
	CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
		go build -trimpath -buildvcs=false \
		-ldflags="-s -w -X main.version=${version}" \
		-o "$out/icloud-mcp-$os-$arch" ./cmd/icloud-mcp
	[ -s "$out/icloud-mcp-$os-$arch" ] || die "build produced no binary: $target"
done
