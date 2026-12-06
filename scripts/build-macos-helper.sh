#!/bin/sh
# Builds the macOS helper as IcloudMcpHelper.app for macOS arm64.
#
# Usage: build-macos-helper.sh [--dev-client-cdhash <cdhash>]
#
# Without an option the helper accepts only the signed release client:
# identifier io.github.thomascrouzet.icloud-mcp, team 7LJSG2GM3X.
#
# --dev-client-cdhash <cdhash> makes a development helper. It sets the Swift
# condition ICLOUDMCP_DEV_CLIENT_PIN and writes the 40 hex character cdhash
# of one local icloud-mcp binary (the CDHash line of `codesign -dvvv`) to
# Info.plist. That helper accepts only this binary and prints a warning at
# start. Never ship it. It builds in .build-dev, apart from release builds.
#
# Environment:
#   CODESIGN_IDENTITY  signing identity; default "-" (ad hoc).
#   HELPER_VERSION     CFBundleShortVersionString and CFBundleVersion, as
#                      MAJOR.MINOR.PATCH; default from Info.plist.
#   OUT_DIR            output directory; default helper/macos/.build/bundle
#                      (.build-dev/bundle for a development helper).
#
# The signature always carries helper/macos/IcloudMcpHelper.entitlements:
# under the hardened runtime, macOS denies the Reminders prompt without the
# calendars entitlement (it covers EventKit Reminders too), and it denies the
# Photos prompt without the photos-library entitlement. An entitlement alone
# shows no prompt: the helper asks only in the authorize command or at the
# first use of a domain that the profile enables.
#
# The script prints the bundle path on the last line of standard output.
# It is safe to run again: it replaces the bundle each time.
set -eu

usage() {
    echo "usage: build-macos-helper.sh [--dev-client-cdhash <40 hex>]" >&2
    exit 2
}

DEV_CLIENT_CDHASH=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --dev-client-cdhash)
            [ "$#" -ge 2 ] || usage
            DEV_CLIENT_CDHASH=$2
            shift 2
            ;;
        *)
            usage
            ;;
    esac
done
if [ -n "$DEV_CLIENT_CDHASH" ]; then
    if ! printf '%s\n' "$DEV_CLIENT_CDHASH" | grep -Eqx '[0-9a-f]{40}'; then
        echo "build-macos-helper: --dev-client-cdhash needs 40 lower-case hex characters" >&2
        exit 2
    fi
    echo "build-macos-helper: WARNING: development helper pinned to client cdhash $DEV_CLIENT_CDHASH; do not ship it" >&2
fi

if [ -n "${HELPER_VERSION:-}" ]; then
    # The case pattern rejects a newline, which grep -x would read as two lines.
    case "$HELPER_VERSION" in
        *[!0-9.]*)
            echo "build-macos-helper: HELPER_VERSION must look like 1.2.3" >&2
            exit 2
            ;;
    esac
    if ! printf '%s\n' "$HELPER_VERSION" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+'; then
        echo "build-macos-helper: HELPER_VERSION must look like 1.2.3" >&2
        exit 2
    fi
fi

if [ "$(uname -s)" != "Darwin" ]; then
    echo "build-macos-helper: macOS is required" >&2
    exit 1
fi

ROOT=$(cd "$(dirname "$0")/.." && pwd)
PACKAGE="$ROOT/helper/macos"
if [ -n "$DEV_CLIENT_CDHASH" ]; then
    OUT_DIR=${OUT_DIR:-"$PACKAGE/.build-dev/bundle"}
else
    OUT_DIR=${OUT_DIR:-"$PACKAGE/.build/bundle"}
fi
IDENTITY=${CODESIGN_IDENTITY:--}
APP="$OUT_DIR/IcloudMcpHelper.app"

if [ -n "$DEV_CLIENT_CDHASH" ]; then
    set -- --scratch-path "$PACKAGE/.build-dev" -Xswiftc -DICLOUDMCP_DEV_CLIENT_PIN
else
    set -- --scratch-path "$PACKAGE/.build"
fi
swift build --package-path "$PACKAGE" -c release --arch arm64 "$@" \
    --product icloud-mcp-helper >&2
BIN_DIR=$(swift build --package-path "$PACKAGE" -c release --arch arm64 "$@" --show-bin-path)
BINARY="$BIN_DIR/icloud-mcp-helper"
if [ ! -x "$BINARY" ]; then
    echo "build-macos-helper: missing binary $BINARY" >&2
    exit 1
fi

mkdir -p "$OUT_DIR"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS"
cp "$BINARY" "$APP/Contents/MacOS/icloud-mcp-helper"
cp "$PACKAGE/Info.plist" "$APP/Contents/Info.plist"
printf 'APPL????' > "$APP/Contents/PkgInfo"
if [ -n "${HELPER_VERSION:-}" ]; then
    /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $HELPER_VERSION" \
        "$APP/Contents/Info.plist"
    /usr/libexec/PlistBuddy -c "Set :CFBundleVersion $HELPER_VERSION" \
        "$APP/Contents/Info.plist"
fi
if [ -n "$DEV_CLIENT_CDHASH" ]; then
    /usr/libexec/PlistBuddy -c "Add :IcloudMcpDevClientCDHash string $DEV_CLIENT_CDHASH" \
        "$APP/Contents/Info.plist"
fi
plutil -lint "$APP/Contents/Info.plist" >&2

# Ad hoc signatures cannot carry a secure timestamp.
if [ "$IDENTITY" = "-" ]; then
    TIMESTAMP="--timestamp=none"
else
    TIMESTAMP="--timestamp"
fi
ENTITLEMENTS="$PACKAGE/IcloudMcpHelper.entitlements"
plutil -lint "$ENTITLEMENTS" >&2
codesign --force --options runtime "$TIMESTAMP" --entitlements "$ENTITLEMENTS" \
    --sign "$IDENTITY" "$APP" >&2
codesign --verify --strict --verbose=2 "$APP" >&2

echo "$APP"
