#!/bin/sh
# Builds the Reminders helper as IcloudMcpReminders.app for macOS arm64.
#
# Environment:
#   CODESIGN_IDENTITY  signing identity; default "-" (ad hoc).
#   HELPER_VERSION     CFBundleShortVersionString; default from Info.plist.
#   OUT_DIR            output directory; default helper/reminders/.build/bundle.
#
# The script prints the bundle path on the last line of standard output.
# It is safe to run again: it replaces the bundle each time.
set -eu

if [ "$(uname -s)" != "Darwin" ]; then
    echo "build-reminders-helper: macOS is required" >&2
    exit 1
fi

ROOT=$(cd "$(dirname "$0")/.." && pwd)
PACKAGE="$ROOT/helper/reminders"
OUT_DIR=${OUT_DIR:-"$PACKAGE/.build/bundle"}
IDENTITY=${CODESIGN_IDENTITY:--}
APP="$OUT_DIR/IcloudMcpReminders.app"

swift build --package-path "$PACKAGE" -c release --arch arm64 \
    --product icloud-mcp-reminders >&2
BIN_DIR=$(swift build --package-path "$PACKAGE" -c release --arch arm64 --show-bin-path)
BINARY="$BIN_DIR/icloud-mcp-reminders"
if [ ! -x "$BINARY" ]; then
    echo "build-reminders-helper: missing binary $BINARY" >&2
    exit 1
fi

mkdir -p "$OUT_DIR"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS"
cp "$BINARY" "$APP/Contents/MacOS/icloud-mcp-reminders"
cp "$PACKAGE/Info.plist" "$APP/Contents/Info.plist"
printf 'APPL????' > "$APP/Contents/PkgInfo"
if [ -n "${HELPER_VERSION:-}" ]; then
    /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $HELPER_VERSION" \
        "$APP/Contents/Info.plist"
fi
plutil -lint "$APP/Contents/Info.plist" >&2

# Ad hoc signatures cannot carry a secure timestamp.
if [ "$IDENTITY" = "-" ]; then
    TIMESTAMP="--timestamp=none"
else
    TIMESTAMP="--timestamp"
fi
codesign --force --options runtime "$TIMESTAMP" --sign "$IDENTITY" "$APP" >&2
codesign --verify --strict --verbose=2 "$APP" >&2

echo "$APP"
