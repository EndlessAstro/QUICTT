#!/bin/sh
# /opt/etc/ndm/netfilter.d/100-quictt.sh
# Idempotent Netfilter hook for Entware / router netfilter reloads.
# Ensures WAN UDP ingress, NAT MASQUERADE, forwarding, DNS redirect, and TCP MSS clamping.

[ "${type:-}" = "ip6tables" ] && exit 0

SUBNET="10.77.0.0/24"
PORT="56000"
IFACE_GLOB="opkgtun+"
ALT_IFACE="quictt+"
CONF_JSON="/opt/etc/quictt/config.json"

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

command -v iptables >/dev/null 2>&1 || exit 0

# Allow inbound QUICTT encrypted UDP tunnel packets from WAN/LAN
iptables -C INPUT -p udp --dport "$PORT" -j ACCEPT 2>/dev/null || \
    iptables -I INPUT 1 -p udp --dport "$PORT" -j ACCEPT

# Insert MASQUERADE at top of POSTROUTING before router default chains
iptables -t nat -C POSTROUTING -s "$SUBNET" ! -d "$SUBNET" -j MASQUERADE 2>/dev/null || \
    iptables -t nat -I POSTROUTING 1 -s "$SUBNET" ! -d "$SUBNET" -j MASQUERADE

# Allow tunnel DNS/management ingress, forwarding, DNS redirect to router resolver, and MSS clamping
for dev in "$IFACE_GLOB" "$ALT_IFACE"; do
    iptables -C INPUT -i "$dev" -j ACCEPT 2>/dev/null || \
        iptables -I INPUT 1 -i "$dev" -j ACCEPT
    iptables -C FORWARD -i "$dev" -j ACCEPT 2>/dev/null || \
        iptables -I FORWARD 1 -i "$dev" -j ACCEPT
    iptables -C FORWARD -o "$dev" -j ACCEPT 2>/dev/null || \
        iptables -I FORWARD 1 -o "$dev" -j ACCEPT
    iptables -t nat -C PREROUTING -i "$dev" -p udp --dport 53 -j REDIRECT --to-ports 53 2>/dev/null || \
        iptables -t nat -I PREROUTING 1 -i "$dev" -p udp --dport 53 -j REDIRECT --to-ports 53
    iptables -t nat -C PREROUTING -i "$dev" -p tcp --dport 53 -j REDIRECT --to-ports 53 2>/dev/null || \
        iptables -t nat -I PREROUTING 1 -i "$dev" -p tcp --dport 53 -j REDIRECT --to-ports 53
    iptables -t mangle -C FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
        iptables -t mangle -A FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
done

exit 0
