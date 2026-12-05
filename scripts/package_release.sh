#!/usr/bin/env bash
# Package prebuilt release binaries into the release archives and checksums.
#
# Use: ./scripts/package_release.sh VERSION BINARIES_DIR [DIST_DIR [HELPER_DIR]]
#
# BINARIES_DIR holds one executable per target, named
# icloud-mcp-<os>-<arch>, for linux/amd64, linux/arm64, and darwin/arm64.
# The archive layout matches make release-all: the icloud-mcp executable,
# LICENSE, and THIRD_PARTY_NOTICES.md at the archive root.
#
# HELPER_DIR is optional. It holds IcloudMcpReminders.app. When it is set, the
# darwin archive also carries the app at its root, next to icloud-mcp, with the
# file modes unchanged. The Linux archives never carry it. A signature covers
# the bytes of the app, so the script copies the tree and changes nothing.
#
# The script refuses an existing output. It keeps a failed staging directory
# for inspection and removes a successful one. It downloads nothing and needs
# no network.
set -euo pipefail

project=icloud-mcp
version="${1:-}"
binaries="${2:-}"
dist="${3:-dist}"
helper="${4:-}"
targets="linux/amd64 linux/arm64 darwin/arm64"
release_files="LICENSE THIRD_PARTY_NOTICES.md"

if ! printf '%s\n' "$version" | LC_ALL=C grep -Eq \
  '^v[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?$'; then
  echo "VERSION must be a release version (for example, v0.4.2)" >&2
  exit 1
fi
if [ -z "$binaries" ] || [ ! -d "$binaries" ]; then
  echo "BINARIES_DIR must name the directory of prebuilt binaries" >&2
  exit 1
fi
if [ ! -d "cmd/$project" ] || [ ! -f LICENSE ] || [ ! -f THIRD_PARTY_NOTICES.md ]; then
  echo "run this script from the repository root" >&2
  exit 1
fi

if [ -n "$helper" ]; then
  if [ ! -d "$helper/IcloudMcpReminders.app" ] || [ -L "$helper/IcloudMcpReminders.app" ]; then
    echo "HELPER_DIR must hold IcloudMcpReminders.app: $helper" >&2
    exit 1
  fi
  python3 scripts/helper_bundle.py check "$helper/IcloudMcpReminders.app" >&2 || exit 1
fi

dist="$(cd "$dist" 2>/dev/null && pwd -P)" || {
  echo "DIST_DIR does not exist: $dist" >&2
  exit 1
}
checksums="$project-$version-checksums.txt"
archives=""
for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  archives="$archives $project-$version-$os-$arch.tar.gz"
  binary="$binaries/$project-$os-$arch"
  if [ ! -f "$binary" ] || [ -L "$binary" ]; then
    echo "missing prebuilt binary: $binary" >&2
    exit 1
  fi
  if [ ! -s "$binary" ]; then
    echo "prebuilt binary is empty: $binary" >&2
    exit 1
  fi
done
for output in $archives "$checksums"; do
  if [ -e "$dist/$output" ] || [ -L "$dist/$output" ]; then
    echo "release output already exists: $dist/$output" >&2
    exit 1
  fi
done

stage="$(mktemp -d "$dist/.release-$version.XXXXXX")"
cleanup_stage() {
  status=$?
  if [ "$status" -eq 0 ]; then
    if ! find "$stage" -depth -delete; then
      status=1
      echo "Release staging cleanup failed: $stage" >&2
    fi
  else
    echo "Release staging retained: $stage" >&2
  fi
  exit "$status"
}
trap cleanup_stage 0

for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  binary="$binaries/$project-$os-$arch"
  package="$stage/package-$os-$arch"
  archive="$project-$version-$os-$arch.tar.gz"
  mkdir -p "$package"
  cp "$binary" "$package/$project"
  cp $release_files "$package/"
  members="$project"
  if [ "$os" = "darwin" ] && [ -n "$helper" ]; then
    cp -Rp "$helper/IcloudMcpReminders.app" "$package/IcloudMcpReminders.app"
    members="$members IcloudMcpReminders.app"
  fi
  COPYFILE_DISABLE=1 tar -czf "$stage/$archive" -C "$package" \
    $members $release_files
done
(cd "$stage" && shasum -a 256 \
  "$project-$version-linux-amd64.tar.gz" \
  "$project-$version-linux-arm64.tar.gz" \
  "$project-$version-darwin-arm64.tar.gz" \
  >"$checksums")
for output in $archives; do
  ln "$stage/$output" "$dist/$output"
done
ln "$stage/$checksums" "$dist/$checksums"
ls -la "$dist"
