#!/bin/sh
# /opt/etc/ndm/netfilter.d/100-quictt.sh
# Idempotent Netfilter hook for Netcraze/Keenetic NDMS.
# Restores NAT, forwarding, and TCP MSS clamping whenever firmware reloads iptables.

[ "$type" = "ip6tables" ] && exit 0

SUBNET="10.77.0.0/24"
IFACE_GLOB="opkgtun+"
ALT_IFACE="quictt+"

if [ -f /opt/etc/quictt/env ]; then
    # shellcheck disable=SC1091
    . /opt/etc/quictt/env
fi

command -v iptables >/dev/null 2>&1 || exit 0

# Ensure MASQUERADE for QUICTT VPN clients going out to WAN or other tunnels (e.g. firc/VLESS)
iptables -t nat -C POSTROUTING -s "$SUBNET" -j MASQUERADE 2>/dev/null || \
    iptables -t nat -A POSTROUTING -s "$SUBNET" -j MASQUERADE

# Allow forwarding in and out of QUICTT OpkgTun/TUN interfaces
for dev in "$IFACE_GLOB" "$ALT_IFACE"; do
    iptables -C FORWARD -i "$dev" -j ACCEPT 2>/dev/null || \
        iptables -I FORWARD 1 -i "$dev" -j ACCEPT
    iptables -C FORWARD -o "$dev" -m state --state RELATED,ESTABLISHED -j ACCEPT 2>/dev/null || \
        iptables -I FORWARD 1 -o "$dev" -m state --state RELATED,ESTABLISHED -j ACCEPT
    iptables -t mangle -C FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu 2>/dev/null || \
        iptables -t mangle -A FORWARD -i "$dev" -p tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu
done

exit 0
