#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT_AAR="${1:-$ROOT/android/app/libs/quictt.aar}"
mkdir -p "$(dirname "$OUT_AAR")"

GOPATH_DIR="$(go env GOPATH)"
export PATH="${GOPATH_DIR}/bin:$PATH"

if ! command -v gomobile >/dev/null 2>&1 || ! command -v gobind >/dev/null 2>&1; then
    echo "Installing gomobile and gobind..."
    go install golang.org/x/mobile/cmd/gomobile@latest
    go install golang.org/x/mobile/cmd/gobind@latest
fi

gomobile init

cp "$ROOT/go.mod" "$ROOT/go.mod.quictt.bak"
cp "$ROOT/go.sum" "$ROOT/go.sum.quictt.bak"
restore_gomod() {
    mv -f "$ROOT/go.mod.quictt.bak" "$ROOT/go.mod"
    mv -f "$ROOT/go.sum.quictt.bak" "$ROOT/go.sum"
}
trap restore_gomod EXIT

(
    cd "$ROOT"
    go get golang.org/x/mobile/bind@latest
    gomobile bind \
        -v \
        -target=android \
        -androidapi 26 \
        -javapkg=com.endlessastro.quictt.core \
        -ldflags="-s -w -checklinkname=0" \
        -o "$OUT_AAR" \
        ./core/mobile
)

ls -lh "$OUT_AAR"
