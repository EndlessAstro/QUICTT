#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
DIST="$ROOT/dist"
mkdir -p "$DIST"

if [ "${QUICTT_SKIP_WEBUI:-0}" != "1" ] && [ -f "$ROOT/webui/package.json" ] && command -v npm >/dev/null 2>&1; then
    echo "Building embedded WebUI..."
    if [ -f "$ROOT/webui/package-lock.json" ]; then
        npm --prefix "$ROOT/webui" ci
    else
        npm --prefix "$ROOT/webui" install
    fi
    npm --prefix "$ROOT/webui" run build
fi

VERSION="${QUICTT_VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo "dev")}"
LDFLAGS="-s -w -X main.Version=${VERSION}"

build_target() {
    local name="$1" goos="$2" goarch="$3" extra_env="${4:-}"
    echo "Building $name (version=$VERSION)..."
    if [ -n "$extra_env" ]; then
        env CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" "$extra_env" \
            go build -C "$ROOT" -trimpath -ldflags "$LDFLAGS" -o "$DIST/$name" ./cmd/quictt-server
    else
        env CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" \
            go build -C "$ROOT" -trimpath -ldflags "$LDFLAGS" -o "$DIST/$name" ./cmd/quictt-server
    fi
}

build_target "quictt-server-linux-arm64"            "linux" "arm64"
build_target "quictt-server-linux-armv7"            "linux" "arm"    "GOARM=7"
build_target "quictt-server-linux-mipsel-softfloat" "linux" "mipsle" "GOMIPS=softfloat"
build_target "quictt-server-linux-amd64"            "linux" "amd64"

cp "$ROOT/scripts/entware/install.sh" "$DIST/install.sh"
chmod +x "$DIST/install.sh" "$DIST"/quictt-server-linux-*

(cd "$DIST" && sha256sum quictt-server-linux-* install.sh > SHA256SUMS.txt)
cat "$DIST/SHA256SUMS.txt"
