#!/usr/bin/env bash
# Link Swift into the Go executable. No Swift binary or source is installed.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
if [[ "$(go env GOHOSTOS)" != darwin ]]; then
  echo "请在装有 Xcode Command Line Tools 的 macOS 上构建桌面版。" >&2
  exit 1
fi
HOST_ARCH="$(go env GOHOSTARCH)"
OUT="${1:-$ROOT/deepsentry}"
ARCH="${2:-$HOST_ARCH}"
case "$ARCH" in
  arm64) swift_arch=arm64 ;;
  amd64) swift_arch=x86_64 ;;
  *) echo "unsupported macOS architecture: $ARCH" >&2; exit 2 ;;
esac
if [[ "$OUT" != /* && "$OUT" != --test ]]; then OUT="$PWD/$OUT"; fi
cd "$ROOT"
STAGE="$(mktemp -d "${TMPDIR:-/tmp}/deepsentry-macos.XXXXXXXX")"
trap 'rm -rf "$STAGE"' EXIT
SDK="$(xcrun --sdk macosx --show-sdk-path)"
export MACOSX_DEPLOYMENT_TARGET=13.0
xcrun swiftc -O -sdk "$SDK" -target "$swift_arch-apple-macos$MACOSX_DEPLOYMENT_TARGET" \
  -runtime-compatibility-version none -parse-as-library -emit-library -static \
  -module-name DeepSentryDesktop internal/desktop/helpers/macos.swift -o "$STAGE/libdsdesktop.a"

export CGO_ENABLED=1 GOOS=darwin GOARCH="$ARCH"
export CGO_LDFLAGS="\"-L$STAGE\" \"-L$SDK/usr/lib/swift\""
if [[ "$OUT" == --test ]]; then
  go test -race -count=1 -tags deepsentry_macos -ldflags=-extldflags=-Wl,-adhoc_codesign ./internal/desktop
  exit
fi

version="$(tr -d '[:space:]' < VERSION)"
label="${DEEPSENTRY_BUILD_LABEL:-2026-12-14-Ultimate}"
ldflags="-s -w -X 'ai-edr/internal/ui.Version=$version' -X 'ai-edr/internal/ui.BuildTime=$label'"
go build -tags deepsentry_macos -trimpath -buildvcs=false -ldflags "$ldflags" -o "$STAGE/deepsentry" ./cmd
codesign --force --sign - --options runtime --identifier com.hx0studio.deepsentry "$STAGE/deepsentry"
codesign --verify --strict "$STAGE/deepsentry"
# The actual program must be the only file in the smoke-test directory.
if [[ "$ARCH" == "$HOST_ARCH" ]]; then
  mkdir "$STAGE/standalone"
  mv "$STAGE/deepsentry" "$STAGE/standalone/deepsentry"
  (
    cd "$STAGE/standalone"
    if [[ "${DEEPSENTRY_COMPUTER_USE_DISABLED:-}" == 1 ]]; then
      echo "已禁用桌面功能，跳过桌面状态自检。" >&2
    else
      DEEPSENTRY_COMPUTER_HELPER=/nonexistent ./deepsentry --computer-status | grep -q '"driver":"macos-coregraphics"'
    fi
    if ./deepsentry --internal-desktop-worker </dev/null 2>/dev/null; then
      echo "desktop worker accepted a direct invocation" >&2
      exit 1
    fi
  )
  mv "$STAGE/standalone/deepsentry" "$STAGE/deepsentry"
fi
mkdir -p "$(dirname "$OUT")"
# Swap the directory entry after verification, including on a different volume.
tmp="$(mktemp "$OUT.tmp.XXXXXXXX")"
trap 'rm -rf "$STAGE"; rm -f "$tmp"' EXIT
cp "$STAGE/deepsentry" "$tmp"
chmod 0755 "$tmp"
mv -f "$tmp" "$OUT"
printf 'Built macOS %s: %s\n' "$ARCH" "$OUT"
