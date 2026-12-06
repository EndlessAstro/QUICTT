#!/bin/sh
# Read-only QUICTT reachability check for a router (Entware) or Linux VPS.
# Usage: sh diagnose.sh [udp-port]
#
# It never changes firewall state; it only prints what the host currently sees.
# Run it as root so socket owners and firewall rules are visible.

PORT="${1:-56000}"

say() { printf '\n== %s ==\n' "$1"; }

say "UDP listener on port $PORT"
if command -v ss >/dev/null 2>&1; then
    ss -lunp 2>/dev/null | grep -E "[:.]${PORT}[[:space:]]" || echo "  not listening on udp/$PORT"
elif command -v netstat >/dev/null 2>&1; then
    netstat -lunp 2>/dev/null | grep -E "[:.]${PORT}[[:space:]]" \
        || netstat -lun 2>/dev/null | grep -E "[:.]${PORT}[[:space:]]" \
        || echo "  not listening on udp/$PORT (or netstat missing)"
else
    echo "  neither ss nor netstat is installed"
fi

say "iptables INPUT rules mentioning udp/$PORT"
# Prefer the Entware binary: NDMS and awg-manager write to the very same
# /opt/sbin/iptables backend, while $PATH may resolve something else.
IPT=""
for cand in /opt/sbin/iptables /usr/sbin/iptables /sbin/iptables; do
    [ -x "$cand" ] && { IPT="$cand"; break; }
done
[ -n "$IPT" ] || IPT=$(command -v iptables 2>/dev/null || true)
if [ -n "$IPT" ]; then
    echo "  using $IPT"
    "$IPT" -S INPUT 2>/dev/null | grep -E "dport ${PORT}([[:space:]]|$)" || echo "  no matching rule (run as root?)"
else
    echo "  iptables not installed"
fi

say "QUICTT daemon watchdog state"
echo "  The daemon re-checks the UDP rule every 10 s and reports it as"
echo "  firewall_rule_present in /api/status (127.0.0.1:2223)."

WEB_PORT=$(sed -n 's/.*"web_ui_addr"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' /opt/etc/quictt/config.json 2>/dev/null | head -n 1)
WEB_PORT=${WEB_PORT##*:}
case "$WEB_PORT" in
    ''|*[!0-9]*) WEB_PORT=2223 ;;
esac

say "Web UI listener (tcp/$WEB_PORT)"
if command -v netstat >/dev/null 2>&1; then
    netstat -ltnp 2>/dev/null | grep -E "[:.]${WEB_PORT}[[:space:]]" || echo "  not listening on tcp/$WEB_PORT"
elif command -v ss >/dev/null 2>&1; then
    ss -ltnp 2>/dev/null | grep -E "[:.]${WEB_PORT}[[:space:]]" || echo "  not listening on tcp/$WEB_PORT"
else
    echo "  neither netstat nor ss is installed"
fi

say "iptables INPUT rules for tcp/$WEB_PORT (Web UI)"
if [ -n "$IPT" ]; then
    "$IPT" -S INPUT 2>/dev/null | grep -E "dport ${WEB_PORT}([[:space:]]|$)" || echo "  no matching rule (run as root?)"
else
    echo "  iptables not installed"
fi
echo "  Local check: wget -qO- http://127.0.0.1:$WEB_PORT/api/auth/status"
echo "  From the LAN: http://<router-lan-ip>:$WEB_PORT — if only 127.0.0.1 works,"
echo "  re-run the installer (v0.4.1+) or run:"
echo "    /opt/etc/ndm/netfilter.d/50-quictt-webui.sh iptables"

say "nftables rules mentioning udp/$PORT"
if command -v nft >/dev/null 2>&1; then
    nft list ruleset 2>/dev/null | grep -E "udp dport ${PORT}([[:space:]]|$)" || echo "  no matching rule (run as root?)"
else
    echo "  nft not installed"
fi

say "ufw / firewalld status"
command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | head -n 5
command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state 2>/dev/null

say "interface addresses"
if command -v ip >/dev/null 2>&1; then
    ip -4 addr show 2>/dev/null | awk '/inet / { print "  " $2 " on " $NF }'
else
    ifconfig -a 2>/dev/null | awk '/inet / { print "  " $2 }'
fi

say "QUICTT process"
ps 2>/dev/null | grep -E "quictt-server" | grep -v grep || echo "  quictt-server is not running"

say "next steps"
cat <<EOF
  1. If the port is not listening, start it: /opt/etc/init.d/S99quictt restart
  2. If there is no firewall rule, restart it (it re-applies rules) or run:
       iptables -I INPUT 1 -p udp --dport $PORT -j ACCEPT
  3. If the host has a rule but clients still time out, open UDP $PORT in the
     cloud provider's security group / external firewall panel.
  4. On the server, watch real packets: tcpdump -ni any udp port $PORT
     (the Web UI dashboard "Получено UDP" counter shows the same thing).
EOF
