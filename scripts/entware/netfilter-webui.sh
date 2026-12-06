#!/bin/sh
# /opt/etc/ndm/netfilter.d/50-quictt-webui.sh — keep the QUICTT Web UI reachable
#
# NDMS rebuilds the INPUT chain on every reload (awg-manager, fw updates, WAN
# reconnect) and drops foreign rules, so tcp/<port> disappears while the
# quictt-server daemon keeps running and listening. The daemon's own watchdog
# repairs it within 10 s; this hook makes the repair immediate, at the moment
# NDMS finishes rebuilding the chain, so the panel does not blink out.
#
# Hook contract (NDMS): $1 is the netfilter backend ("iptables" or "nftables").
# It must be cheap, idempotent and must never block the reload.

CONF_DIR="${QUICTT_CONF_DIR:-/opt/etc/quictt}"
CONF="$CONF_DIR/config.json"
DEFAULT_PORT=2223

log() {
    logger -t quictt-webui "$*" 2>/dev/null || true
}

web_port() {
    port=""
    if [ -r "$CONF" ]; then
        # config.json is one line per field; grab the value of "web_ui_addr".
        addr=$(sed -n 's/.*"web_ui_addr"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$CONF" | head -n 1)
        case "$addr" in
            *:*) port=${addr##*:} ;;
        esac
    fi
    case "$port" in
        ''|*[!0-9]*) port=$DEFAULT_PORT ;;
    esac
    echo "$port"
}

ipt() {
    for cand in /opt/sbin/iptables /usr/sbin/iptables /sbin/iptables; do
        [ -x "$cand" ] && { "$cand" "$@"; return $?; }
    done
    command -v iptables >/dev/null 2>&1 && iptables "$@"
}

PORT=$(web_port)

case "${1:-iptables}" in
    nftables)
        # Routers with the nft backend: add the rule only if the chain exists.
        if command -v nft >/dev/null 2>&1; then
            nft list chain inet filter input >/dev/null 2>&1 &&
                nft add rule inet filter input tcp dport "$PORT" accept 2>/dev/null ||
                log "nft backend: could not add tcp/$PORT rule"
        fi
        ;;
    *)
        if ipt -C INPUT -p tcp --dport "$PORT" -j ACCEPT 2>/dev/null; then
            :
        elif ipt -I INPUT 1 -p tcp --dport "$PORT" -j ACCEPT 2>/dev/null; then
            log "restored tcp/$PORT accept rule for the Web UI"
        else
            log "could not add tcp/$PORT accept rule (is this root?)"
        fi
        ;;
esac

exit 0
