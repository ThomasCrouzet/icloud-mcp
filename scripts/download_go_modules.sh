#!/usr/bin/env bash
# Download the Go modules that later CI steps need, with bounded retries.
#
# A Go module proxy stream error then fails one download attempt, not a lint,
# test, or build step. Each download keeps checksum verification: go.sum for
# this module, and the checksum database for the tool modules.
#
# Usage: bash scripts/download_go_modules.sh [package@version ...]
#
# Each package@version argument is a tool that a later step runs or installs.
# The script downloads its complete module graph and builds nothing.
set -euo pipefail

attempts=3
delay=10

download() {
	# Bash ignores set -e in an until condition, so return each status.
	go mod download || return 1
	local tool output
	for tool in "$@"; do
		# -n writes the build commands to stderr and does not run them. Go
		# still resolves and downloads every module that the build needs.
		if ! output="$(go install -n "$tool" 2>&1)"; then
			printf '%s\n' "$output" >&2
			return 1
		fi
	done
}

attempt=1
until download "$@"; do
	if [ "$attempt" -ge "$attempts" ]; then
		echo "Go module download failed after $attempts attempts" >&2
		exit 1
	fi
	echo "Go module download attempt $attempt failed. Next attempt in $delay s." >&2
	sleep "$delay"
	attempt=$((attempt + 1))
	delay=$((delay * 2))
done
