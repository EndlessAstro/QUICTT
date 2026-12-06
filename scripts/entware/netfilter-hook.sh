#!/bin/sh
# /opt/etc/ndm/netfilter.d/100-quictt.sh
# Idempotent Netfilter hook for Entware / router netfilter reloads.
# Ensures WAN UDP ingress, NAT MASQUERADE, forwarding, rp_filter=0, targeted local DNS DNAT, and TCP MSS clamping.

# NDMS invokes hooks with a minimal PATH that usually does not include
# /opt/sbin, where Entware keeps iptables. Without this the old hook silently
# exited and never opened the UDP tunnel port.
PATH="/opt/sbin:/opt/bin:/usr/sbin:/usr/bin:/sbin:/bin:${PATH:-}"
export PATH

[ "${type:-}" = "ip6tables" ] && exit 0

SUBNET="10.77.0.0/24"
SERVER_IP="10.77.0.1"
PORT="56000"
IFACE_GLOB="opkgtun+"
ALT_IFACE="quictt+"
CONF_JSON="/opt/etc/quictt/config.json"
LOG_FILE="/opt/var/log/quictt-netfilter.log"

log() {
    [ -d /opt/var/log ] && echo "$(date '+%Y-%m-%d %H:%M:%S') $*" >>"$LOG_FILE" 2>/dev/null || true
}

if [ -f /opt/etc/quictt/env ]; then
    # shellcheck disable=SC1091
    . /opt/etc/quictt/env
fi

if [ -r "$CONF_JSON" ]; then
    PARSED_PORT=$(awk -F: '/"listen_addr"/ { gsub(/[^0-9]/, "", $NF); if ($NF != "") { print $NF; exit } }' "$CONF_JSON" 2>/dev/null || true)
    if [ -n "${PARSED_PORT:-}" ]; then
        PORT="$PARSED_PORT"
    fi
fi

if [ -w /proc/sys/net/ipv4/ip_forward ]; then
    echo 1 >/proc/sys/net/ipv4/ip_forward 2>/dev/null || true
fi

# Disable reverse-path filtering so policy-routed OpkgTun traffic is never dropped.
for rp in /proc/sys/net/ipv4/conf/all/rp_filter \
          /proc/sys/net/ipv4/conf/default/rp_filter \
          /proc/sys/net/ipv4/conf/opkgtun*/rp_filter \
          /proc/sys/net/ipv4/conf/quictt*/rp_filter; do
    if [ -w "$rp" ]; then
        echo 0 >"$rp" 2>/dev/null || true
    fi
done

IPT=""
for cand in /opt/sbin/iptables /usr/sbin/iptables /sbin/iptables iptables; do
    if command -v "$cand" >/dev/null 2>&1; then
        IPT="$cand"
        break
    fi
done
if [ -z "$IPT" ]; then
    log "iptables not found; cannot open udp/$PORT"
    exit 0
fi

# Allow inbound QUICTT encrypted UDP tunnel packets from WAN/LAN.
# The daemon also watches this rule every 10 s (firewall.StartFirewallWatch) and
# re-inserts it if NDMS or awg-manager rebuild the INPUT chain without it.
"$IPT" -C INPUT -p udp --dport "$PORT" -j ACCEPT 2>/dev/null || \
    "$IPT" -I INPUT 1 -p udp --dport "$PORT" -j ACCEPT
log "ensured INPUT ACCEPT for udp/$PORT via $IPT"

# Insert MASQUERADE at top of POSTROUTING before router default chains
"$IPT" -t nat -C POSTROUTING -s "$SUBNET" ! -d "$SUBNET" -j MASQUERADE 2>/dev/null || \
    "$IPT" -t nat -I POSTROUTING 1 -s "$SUBNET" ! -d "$SUBNET" -j MASQUERADE

# Detect router LAN IP (br0) for optional targeted DNAT of 10.77.0.1:53 -> br0:53
LAN_IP=""
if command -v ip >/dev/null 2>&1; then
    LAN_IP=$(ip -4 addr show dev br0 2>/dev/null | awk '/inet / { split($2, a, "/"); print a[1]; exit }' || true)
fi

for dev in "$IFACE_GLOB" "$ALT_IFACE"; do
    # Actively remove legacy blanket REDIRECT --to-ports 53 rules from older versions
    while "$IPT" -t nat -D PREROUTING -i "$dev" -p udp --dport 53 -j REDIRECT --to-ports 53 2>/dev/null; do :; done
    while "$IPT" -t nat -D PREROUTING -i "$dev" -p tcp --dport 53 -j REDIRECT --to-ports 53 2>/dev/null; do :; done

    "$IPT" -C INPUT -i "$dev" -j ACCEPT 2>/dev/null || \
        "$IPT" -I INPUT 1 -i "$dev" -j ACCEPT
    "$IPT" -C FORWARD -i "$dev" -j ACCEPT 2>/dev/null || \
        "$IPT" -I FORWARD 1 -i "$dev" -j ACCEPT
    "$IPT" -C FORWARD -o "$dev" -j ACCEPT 2>/dev/null || \
        "$IPT" -I FORWARD 1 -o "$dev" -j ACCEPT

    # Forward queries explicitly addressed to the tunnel server IP (10.77.0.1:53) to router dns-proxy;
    # leave public DNS resolvers (1.1.1.1, 8.8.8.8, 77.88.8.8, etc.) untouched.
    if [ -n "${LAN_IP:-}" ]; then
        "$IPT" -t nat -C PREROUTING -i "$dev" -d "$SERVER_IP" -p udp --dport 53 -j DNAT --to-destination "${LAN_IP}:53" 2>/dev/null || \
            "$IPT" -t nat -I PREROUTING 1 -i "$dev" -d "$SERVER_IP" -p udp --dport 53 -j DNAT --to-destination "${LAN_IP}:53"
        "$IPT" -t nat -C PREROUTING -i "$dev" -d "$SERVER_IP" -p tcp --dport 53 -j DNAT --to-destination "${LAN_IP}:53" 2>/dev/null || \
            "$IPT" -t nat -I PREROUTING 1 -i "$dev" -d "$SERVER_IP" -p tcp --dport 53 -j DNAT --to-destination "${LAN_IP}:53"
    fi

    "$IPT" -t mangle -C FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
        "$IPT" -t mangle -A FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
done

exit 0
