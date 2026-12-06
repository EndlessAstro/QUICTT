#!/usr/bin/env bash
set -euo pipefail
export COPYFILE_DISABLE=1

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
DIST="$ROOT/dist"
VERSION="${QUICTT_VERSION:-$(tr -d '[:space:]' < "$ROOT/VERSION" 2>/dev/null || echo "0.1.0")}"
VERSION="${VERSION#v}"

verify_elf_arch() {
    local bin_path="$1"
    local go_arch="$2"
    local magic class endian machine_hex
    magic="$(od -An -tx1 -N4 "$bin_path" | tr -d ' \n')"
    if [[ "$magic" != "7f454c46" ]]; then
        echo "Error: $bin_path is not an ELF binary (magic=$magic)" >&2
        return 1
    fi
    class="$(od -An -tu1 -j4 -N1 "$bin_path" | tr -d ' \n')"
    endian="$(od -An -tu1 -j5 -N1 "$bin_path" | tr -d ' \n')"
    machine_hex="$(od -An -tx1 -j18 -N2 "$bin_path" | tr -d ' \n')"
    case "$go_arch" in
        arm64)
            [[ "$class" == "2" && "$endian" == "1" && "$machine_hex" == "b700" ]] || return 1
            ;;
        arm)
            [[ "$class" == "1" && "$endian" == "1" && "$machine_hex" == "2800" ]] || return 1
            ;;
        mipsle)
            [[ "$class" == "1" && "$endian" == "1" && "$machine_hex" == "0800" ]] || return 1
            ;;
        amd64)
            [[ "$class" == "2" && "$endian" == "1" && "$machine_hex" == "3e00" ]] || return 1
            ;;
        *)
            return 1
            ;;
    esac
    return 0
}

build_ipk_one() {
    local entware_arch="$1"
    local src_bin="$2"
    local go_arch="$3"

    if [[ ! -f "$src_bin" ]]; then
        echo "Error: missing binary $src_bin (run scripts/build-server.sh first)" >&2
        exit 1
    fi
    if ! verify_elf_arch "$src_bin" "$go_arch"; then
        echo "Error: ELF header mismatch for $src_bin ($go_arch)" >&2
        exit 1
    fi

    local work
    work="$(mktemp -d)"
    mkdir -p "$work/CONTROL" "$work/opt/bin" "$work/opt/etc/quictt" "$work/opt/etc/init.d" "$work/opt/etc/ndm/netfilter.d"

    cp "$src_bin" "$work/opt/bin/quictt-server"
    cp "$ROOT/scripts/entware/S99quictt" "$work/opt/etc/init.d/S99quictt"
    cp "$ROOT/scripts/entware/netfilter-hook.sh" "$work/opt/etc/ndm/netfilter.d/100-quictt.sh"
    cp "$ROOT/scripts/entware/netfilter-webui.sh" "$work/opt/etc/ndm/netfilter.d/50-quictt-webui.sh"
    cp "$ROOT/scripts/entware/diagnose.sh" "$work/opt/bin/quictt-diagnose"
    chmod 755 "$work/opt/bin/quictt-server" "$work/opt/bin/quictt-diagnose" "$work/opt/etc/init.d/S99quictt" "$work/opt/etc/ndm/netfilter.d/100-quictt.sh" "$work/opt/etc/ndm/netfilter.d/50-quictt-webui.sh"

    cat > "$work/CONTROL/control" <<EOF
Package: quictt
Version: ${VERSION}
Section: net
Architecture: ${entware_arch}
Maintainer: EndlessAstro <https://github.com/EndlessAstro/QUICTT>
License: GPL-3.0
Description: QUICTT L3 VPN server with embedded Web UI
 Open-source L3 VPN daemon over QUIC (RFC 9000/9221) with direct AEAD obfuscation,
 TURN relay pool support, OpkgTun RCI auto-allocation, and embedded Web UI on port 2223.
EOF

    : > "$work/CONTROL/conffiles"

    cat > "$work/CONTROL/postinst" <<'EOF'
#!/bin/sh
chmod +x /opt/bin/quictt-server /opt/bin/quictt-diagnose /opt/etc/init.d/S99quictt /opt/etc/ndm/netfilter.d/100-quictt.sh /opt/etc/ndm/netfilter.d/50-quictt-webui.sh
mkdir -p /opt/etc/quictt
if [ -x /opt/etc/init.d/S99quictt ]; then
    EXISTING=$(/opt/bin/quictt-server -config-dir /opt/etc/quictt -list-clients 2>/dev/null || true)
    if printf '%s' "$EXISTING" | grep -q "No clients configured"; then
        /opt/bin/quictt-server -config-dir /opt/etc/quictt -add-client "MainPhone" >/dev/null 2>&1 || true
    fi
    /opt/etc/init.d/S99quictt restart >/dev/null 2>&1 || /opt/etc/init.d/S99quictt start >/dev/null 2>&1 || true
fi
exit 0
EOF

    cat > "$work/CONTROL/prerm" <<'EOF'
#!/bin/sh
if [ -x /opt/etc/init.d/S99quictt ]; then
    /opt/etc/init.d/S99quictt stop >/dev/null 2>&1 || true
fi
exit 0
EOF

    chmod 755 "$work/CONTROL/postinst" "$work/CONTROL/prerm"

    echo "2.0" > "$work/debian-binary"
    tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work/CONTROL" -czf "$work/control.tar.gz" control conffiles postinst prerm
    tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work" -czf "$work/data.tar.gz" ./opt

    local out_ipk="$DIST/quictt_${VERSION}_${entware_arch}.ipk"
    mkdir -p "$DIST"
    tar --format=ustar --numeric-owner --owner=0 --group=0 -C "$work" -czf "$out_ipk" ./debian-binary ./data.tar.gz ./control.tar.gz

    rm -rf "$work"
    echo "Built Entware IPK: $out_ipk"
}

build_ipk_one "aarch64-3.10" "$DIST/quictt-server-linux-arm64"            "arm64"
build_ipk_one "mipsel-3.4"   "$DIST/quictt-server-linux-mipsel-softfloat" "mipsle"
build_ipk_one "armv7-3.2"    "$DIST/quictt-server-linux-armv7"            "arm"
build_ipk_one "x64-3.2"      "$DIST/quictt-server-linux-amd64"            "amd64"

(
    cd "$DIST"
    sha256sum quictt-server-linux-* ./*.ipk install.sh > SHA256SUMS.txt
)
cat "$DIST/SHA256SUMS.txt"
