#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

echo "==> Building frontend (web/dist)"
cd "${ROOT_DIR}/web"
pnpm build

cd "${ROOT_DIR}"

if [[ -d "./cmd/relay" ]]; then
  mkdir -p "${ROOT_DIR}/dist"

  echo "==> Building dist/relay-darwin-arm64"
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o "${ROOT_DIR}/dist/relay-darwin-arm64" ./cmd/relay

  echo "==> Building dist/relay-windows-amd64.exe"
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o "${ROOT_DIR}/dist/relay-windows-amd64.exe" ./cmd/relay

  echo "==> Build complete:"
  ls -lh "${ROOT_DIR}/dist"
else
  echo "==> ./cmd/relay does not exist yet; skipping Go binary compilation."
fi
