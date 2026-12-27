#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST_DIR="${ROOT_DIR}/dist"
BINARY="${DIST_DIR}/relay-darwin-arm64"
APP="${DIST_DIR}/Relay.app"
ICON="${ROOT_DIR}/assets/relay-icon.png"
REBUILD=false
INSTALL=false

usage() {
    echo "Usage: $0 [--rebuild] [--icon path] [--install]"
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --rebuild)
            REBUILD=true
            shift
            ;;
        --install)
            INSTALL=true
            shift
            ;;
        --icon)
            if [[ $# -lt 2 || -z "$2" || "$2" == --* ]]; then
                echo "--icon requires an image path" >&2
                exit 1
            fi
            ICON="$2"
            if [[ "$ICON" != /* ]]; then
                ICON="${PWD}/${ICON}"
            fi
            if [[ ! -f "$ICON" ]]; then
                echo "Icon image not found: $ICON" >&2
                exit 1
            fi
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Unknown argument: $1" >&2
            usage >&2
            exit 1
            ;;
    esac
done

if $REBUILD || [[ ! -f "$BINARY" ]]; then
    "${ROOT_DIR}/scripts/build.sh"
fi

STAGING="$(mktemp -d "${DIST_DIR}/.relay-app.XXXXXX")"
trap 'rm -rf "$STAGING"' EXIT
BUNDLE="${STAGING}/Relay.app"
CONTENTS="${BUNDLE}/Contents"
mkdir -p "${CONTENTS}/MacOS" "${CONTENTS}/Resources"

cp "$BINARY" "${CONTENTS}/MacOS/relay-server"
cat > "${CONTENTS}/MacOS/Relay" <<'LAUNCHER'
#!/bin/bash
set -e

DIR="$(cd "$(dirname "$0")" && pwd)"
URL="http://localhost:8080"
INFO_URL="http://127.0.0.1:8080/api/v1/info"

if curl -sf --max-time 1 "$INFO_URL" >/dev/null; then
    open "$URL"
    exit 0
fi

mkdir -p "$HOME/Library/Logs"
nohup "$DIR/relay-server" --port 8080 --no-open >> "$HOME/Library/Logs/Relay.log" 2>&1 </dev/null &

SECONDS=0
while (( SECONDS < 5 )); do
    if curl -sf --max-time 0.2 "$INFO_URL" >/dev/null; then
        break
    fi
    if (( SECONDS >= 5 )); then
        break
    fi
    sleep 0.2
done
open "$URL"
LAUNCHER
chmod +x "${CONTENTS}/MacOS/Relay" "${CONTENTS}/MacOS/relay-server"

cat > "${CONTENTS}/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleName</key>
    <string>Relay</string>
    <key>CFBundleDisplayName</key>
    <string>Relay</string>
    <key>CFBundleIdentifier</key>
    <string>local.relay.app</string>
    <key>CFBundleVersion</key>
    <string>2.0.0</string>
    <key>CFBundleShortVersionString</key>
    <string>2.0.0</string>
    <key>CFBundleExecutable</key>
    <string>Relay</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleIconFile</key>
    <string>AppIcon</string>
    <key>LSMinimumSystemVersion</key>
    <string>13.0</string>
    <key>NSLocalNetworkUsageDescription</key>
    <string>Relay discovers and streams media across devices on your local Wi-Fi network.</string>
</dict>
</plist>
PLIST

if [[ -f "$ICON" ]]; then
    ICONSET="${STAGING}/AppIcon.iconset"
    mkdir -p "$ICONSET"
    for size in 16 32 128 256 512; do
        sips -s format png -z "$size" "$size" "$ICON" \
            --out "${ICONSET}/icon_${size}x${size}.png" >/dev/null
        doubled=$((size * 2))
        sips -s format png -z "$doubled" "$doubled" "$ICON" \
            --out "${ICONSET}/icon_${size}x${size}@2x.png" >/dev/null
    done
    iconutil -c icns "$ICONSET" -o "${CONTENTS}/Resources/AppIcon.icns"
fi

if command -v codesign >/dev/null 2>&1; then
    codesign --force --deep --sign - "$BUNDLE"
fi

rm -rf "$APP"
mv "$BUNDLE" "$APP"
echo "==> Packaged $APP"

if $INSTALL; then
    rm -rf /Applications/Relay.app
    cp -R "$APP" /Applications/Relay.app
    echo "==> Installed /Applications/Relay.app"
fi
