#!/usr/bin/env bash
# Enforce the aggregate and per-package coverage floors for a Go coverprofile.
# Usage: scripts/check_coverage.sh [coverage.out]
set -euo pipefail

profile="${1:-coverage.out}"
threshold="${COVERAGE_THRESHOLD:-78}"

if [ ! -f "$profile" ]; then
  echo "coverage profile not found: $profile" >&2
  exit 1
fi

pct="$(go tool cover -func="$profile" | tail -1 | awk '{print $3}' | tr -d '%')"
echo "Total coverage: ${pct}% (threshold: ${threshold}%)"
awk -v p="$pct" -v t="$threshold" 'BEGIN { if (p + 0 < t) { exit 1 } }'

check_package_coverage() {
  package="$1"
  floor="$2"
  prefix="$(go list -f '{{.ImportPath}}' "$package")/"
  pct="$(awk -v prefix="$prefix" '
    NR > 1 {
      file = $1
      sub(/:.*/, "", file)
      if (index(file, prefix) != 1) next
      rest = substr(file, length(prefix) + 1)
      if (index(rest, "/") != 0) next
      statements = $(NF - 1)
      total += statements
      if ($NF > 0) covered += statements
    }
    END {
      if (total == 0) exit 2
      printf "%.1f", 100 * covered / total
    }
  ' "$profile")"
  echo "$package coverage: ${pct}% (threshold: ${floor}%)"
  awk -v p="$pct" -v t="$floor" 'BEGIN { if (p + 0 < t) exit 1 }'
}

# Each package under cmd/ and internal/ has a floor here or a reason below. A
# floor is a percentage of the statements in the package itself.
floors="
./internal/contacts 65
./internal/mail 65
./internal/mail/imapadapter 60
./internal/mcptools 75
./internal/security 80
./internal/icloud 78
./internal/config 85
./internal/health 90
./internal/reminders 85
./cmd/icloud-mcp 55
./internal/watch 91
./internal/synctoken 87
./internal/machelper 82
./internal/helperclient 79
./internal/photos 79
./internal/maps 82
./internal/music 80
./internal/onboard 72
./internal/drive 66
./internal/livesmoke 85
"

# Packages without a floor, one reason each.
exempt="
./internal/reminders/reminderstest test support only: its code runs inside the tests of other packages
"

status=0
listed="$(printf '%s\n%s\n' "$floors" "$exempt" | awk 'NF { print $1 }' | sort)"
module="$(go list -m)"
for package in $(go list ./cmd/... ./internal/...); do
  package="./${package#"$module"/}"
  if ! printf '%s\n' "$listed" | grep -qxF -- "$package"; then
    echo "$package has no coverage floor and no reason in scripts/check_coverage.sh" >&2
    status=1
  fi
done

while read -r package floor; do
  [ -n "$package" ] || continue
  if ! check_package_coverage "$package" "$floor"; then
    status=1
  fi
done <<EOF_FLOORS
$floors
EOF_FLOORS
exit "$status"
