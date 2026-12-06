#!/bin/sh
# QUICTT Entware / Netcraze / Keenetic installer
# Usage:
#   wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh

set -eu

REPO="EndlessAstro/QUICTT"
RELEASE_BASE="${QUICTT_RELEASE_BASE_URL:-https://github.com/$REPO/releases/latest/download}"
RAW_BASE="${QUICTT_RAW_BASE_URL:-https://raw.githubusercontent.com/$REPO/main/scripts/entware}"
BIN_PATH="/opt/bin/quictt-server"
BIN_NAME="quictt-server"
CONF_DIR="/opt/etc/quictt"
INIT_PATH="/opt/etc/init.d/S99quictt"
HOOK_PATH="/opt/etc/ndm/netfilter.d/100-quictt.sh"
DIAG_PATH="/opt/bin/quictt-diagnose"
TMP_DIR="/opt/tmp/quictt-install"

log() {
    printf '[QUICTT] %s\n' "$*"
}

fail() {
    printf '[QUICTT ERROR] %s\n' "$*" >&2
    exit 1
}

download_file() {
    url="$1"
    dest="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -o "$dest" "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$dest" "$url"
    else
        fail "Neither curl nor wget found. Install curl with: opkg update && opkg install curl"
    fi
}

detect_arch() {
    if command -v opkg >/dev/null 2>&1; then
        opkg_arch=$(opkg print-architecture 2>/dev/null | awk '{print $2}')
        case "$opkg_arch" in
            *aarch64*|*arm64*) echo "arm64"; return ;;
            *mipsel*) echo "mipsel-softfloat"; return ;;
            *armv7*|*arm-3.4*|*cortex*) echo "armv7"; return ;;
            *x86_64*|*amd64*) echo "amd64"; return ;;
        esac
    fi
    case "$(uname -m)" in
        aarch64|arm64) echo "arm64" ;;
        mipsel|mips) echo "mipsel-softfloat" ;;
        armv7l|armv7) echo "armv7" ;;
        x86_64|amd64) echo "amd64" ;;
        *) fail "Unsupported architecture: $(uname -m)" ;;
    esac
}

verify_sha256() {
    file="$1"
    sums="$2"
    filename=$(basename "$file")
    if ! command -v sha256sum >/dev/null 2>&1; then
        log "sha256sum not found, skipping checksum verification"
        return 0
    fi
    expected=$(awk -v name="$filename" '$2 == name || $2 == ("*" name) {print $1; exit}' "$sums")
    if [ -z "$expected" ]; then
        log "Checksum entry for $filename not found in SHA256SUMS.txt, skipping"
        return 0
    fi
    actual=$(sha256sum "$file" | awk '{print $1}')
    if [ "$expected" != "$actual" ]; then
        fail "Checksum mismatch for $filename! expected=$expected actual=$actual"
    fi
    log "SHA256 checksum verified: $filename"
}

[ -d /opt/bin ] || fail "Entware (/opt) not found. Please mount Entware first."

ARCH=$(detect_arch)
BIN_RELEASE="quictt-server-linux-$ARCH"
log "Detected architecture: $ARCH ($BIN_RELEASE)"

mkdir -p "$TMP_DIR" "$CONF_DIR" /opt/etc/init.d /opt/etc/ndm/netfilter.d

if SCRIPT_DIR=$(CDPATH='' cd -- "$(dirname -- "$0")" 2>/dev/null && pwd); then
    :
else
    SCRIPT_DIR=""
fi

if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/$BIN_RELEASE" ]; then
    log "Using local binary: $SCRIPT_DIR/$BIN_RELEASE"
    cp "$SCRIPT_DIR/$BIN_RELEASE" "$TMP_DIR/$BIN_NAME"
    if [ -f "$SCRIPT_DIR/SHA256SUMS.txt" ]; then
        verify_sha256 "$TMP_DIR/$BIN_NAME" "$SCRIPT_DIR/SHA256SUMS.txt"
    fi
else
    log "Downloading $BIN_RELEASE from $RELEASE_BASE..."
    download_file "$RELEASE_BASE/$BIN_RELEASE" "$TMP_DIR/$BIN_NAME"
    if download_file "$RELEASE_BASE/SHA256SUMS.txt" "$TMP_DIR/SHA256SUMS.txt" 2>/dev/null; then
        verify_sha256 "$TMP_DIR/$BIN_NAME" "$TMP_DIR/SHA256SUMS.txt"
    fi
fi

if [ -x "$INIT_PATH" ]; then
    "$INIT_PATH" stop >/dev/null 2>&1 || true
fi
# A running daemon may have been started by an older init script that kept a
# stale pidfile; make sure nothing holds the old binary before replacing it.
if command -v pidof >/dev/null 2>&1; then
    old_pid=$(pidof "$BIN_RELEASE" 2>/dev/null | awk '{print $1}')
    if [ -n "$old_pid" ]; then
        log "Stopping leftover $BIN_RELEASE (pid $old_pid)"
        kill "$old_pid" 2>/dev/null || true
        sleep 1
        kill -9 "$old_pid" 2>/dev/null || true
    fi
fi

cp "$TMP_DIR/$BIN_NAME" "$BIN_PATH"
chmod +x "$BIN_PATH"

if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/S99quictt" ]; then
    cp "$SCRIPT_DIR/S99quictt" "$INIT_PATH"
else
    download_file "$RAW_BASE/S99quictt" "$INIT_PATH"
fi
chmod +x "$INIT_PATH"

if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/netfilter-hook.sh" ]; then
    cp "$SCRIPT_DIR/netfilter-hook.sh" "$HOOK_PATH"
else
    download_file "$RAW_BASE/netfilter-hook.sh" "$HOOK_PATH"
fi
chmod +x "$HOOK_PATH"

# The Web UI port needs its own hook: the UDP hook never touches TCP, and NDMS
# drops foreign INPUT rules on every reload.
WEBHOOK_PATH="/opt/etc/ndm/netfilter.d/50-quictt-webui.sh"
if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/netfilter-webui.sh" ]; then
    cp "$SCRIPT_DIR/netfilter-webui.sh" "$WEBHOOK_PATH"
else
    download_file "$RAW_BASE/netfilter-webui.sh" "$WEBHOOK_PATH"
fi
chmod +x "$WEBHOOK_PATH"

if [ -n "$SCRIPT_DIR" ] && [ -f "$SCRIPT_DIR/diagnose.sh" ]; then
    cp "$SCRIPT_DIR/diagnose.sh" "$DIAG_PATH"
else
    download_file "$RAW_BASE/diagnose.sh" "$DIAG_PATH"
fi
chmod +x "$DIAG_PATH"

if [ -n "${QUICTT_HOST:-}" ]; then
    "$BIN_PATH" -config-dir "$CONF_DIR" -host "$QUICTT_HOST" -list-clients >/dev/null 2>&1 || true
fi

EXISTING_CLIENTS=$("$BIN_PATH" -config-dir "$CONF_DIR" -list-clients 2>/dev/null || true)
FIRST_URI=""
if printf '%s' "$EXISTING_CLIENTS" | grep -q "No clients configured"; then
    log "Creating initial client profile (MainPhone)..."
    FIRST_URI=$("$BIN_PATH" -config-dir "$CONF_DIR" -add-client "MainPhone")
fi

"$INIT_PATH" start
rm -rf "$TMP_DIR"

echo ""
echo "=========================================================="
echo "  QUICTT Server installed successfully!"
echo "=========================================================="
echo "  Binary:   $BIN_PATH"
echo "  Config:   $CONF_DIR/config.json"
echo "  Service:  $INIT_PATH {start|stop|restart|status}"
echo "  Diagnose: $DIAG_PATH [udp-port]"
echo "  Iface tag: QUICTT (registered on allocated OpkgTun interface via RCI)"
echo "  Web UI:   http://<router-lan-ip>:2223 (tcp/2223 opened in the local firewall)"
if [ -n "$FIRST_URI" ]; then
    echo ""
    printf '%s\n' "$FIRST_URI"
fi
echo "=========================================================="
