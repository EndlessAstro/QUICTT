#!/bin/sh
# Uninstall QUICTT from Entware

set -eu

INIT_PATH="/opt/etc/init.d/S99quictt"
BIN_PATH="/opt/bin/quictt-server"
HOOK_PATH="/opt/etc/ndm/netfilter.d/100-quictt.sh"
WEBHOOK_PATH="/opt/etc/ndm/netfilter.d/50-quictt-webui.sh"
DIAG_PATH="/opt/bin/quictt-diagnose"
CONF_DIR="/opt/etc/quictt"

if [ -x "$INIT_PATH" ]; then
    "$INIT_PATH" stop || true
fi

rm -f "$INIT_PATH" "$BIN_PATH" "$HOOK_PATH" "$WEBHOOK_PATH" "$DIAG_PATH" /opt/var/run/quictt-server.pid /opt/var/log/quictt-server.log

if [ "${1:-}" = "--purge" ]; then
    rm -rf "$CONF_DIR"
    echo "[QUICTT] Uninstalled and purged $CONF_DIR."
else
    echo "[QUICTT] Uninstalled. Config preserved in $CONF_DIR (pass --purge to remove)."
fi
