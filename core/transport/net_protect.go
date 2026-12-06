package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SocketProtector marks an outbound socket file descriptor so Android VpnService
// excludes it from the active TUN route, preventing VPN routing loops.
type SocketProtector func(fd int) bool

// ListenProtectedPacket opens a UDP PacketConn and, if protector is non-nil,
// protects the underlying OS socket before any packet leaves the host.
func ListenProtectedPacket(ctx context.Context, protector SocketProtector) (net.PacketConn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	lc := net.ListenConfig{}
	if protector != nil {
		lc.Control = func(_, _ string, rawConn syscall.RawConn) error {
			var protectErr error
			if err := rawConn.Control(func(fd uintptr) {
				if !protector(int(fd)) {
					protectErr = fmt.Errorf("transport: SocketProtector denied fd %d", fd)
				}
			}); err != nil {
				return err
			}
			return protectErr
		}
	}
	return lc.ListenPacket(ctx, "udp", ":0")
}

// clientSocketBuffer is the requested SO_RCVBUF/SO_SNDBUF size for client
// sockets. A mobile tunnel can burst several thousand packets per second across
// 9 streams; the default buffer drops them before the Go reader is scheduled.
const clientSocketBuffer = 4 << 20

// TunePacketBuffers tries to enlarge the socket buffers of pc. Kernels clamp
// the value to their maximum, and packet connections that do not expose a
// UDP socket simply return an error, so callers treat this as best-effort.
func TunePacketBuffers(pc net.PacketConn) (int, error) {
	type bufferSetter interface {
		SetReadBuffer(int) error
		SetWriteBuffer(int) error
	}
	setter, ok := pc.(bufferSetter)
	if !ok {
		return 0, errors.New("transport: packet connection does not support socket buffers")
	}
	err := setter.SetReadBuffer(clientSocketBuffer)
	if werr := setter.SetWriteBuffer(clientSocketBuffer); err == nil {
		err = werr
	}
	return clientSocketBuffer, err
}

// DialProtectedTCP opens a TCP connection and, if protector is non-nil,
// protects the underlying OS socket before the TCP SYN packet is sent.
func DialProtectedTCP(ctx context.Context, addr string, protector SocketProtector) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	d := net.Dialer{Timeout: 8 * time.Second}
	if protector != nil {
		d.Control = func(_, _ string, rawConn syscall.RawConn) error {
			var protectErr error
			if err := rawConn.Control(func(fd uintptr) {
				if !protector(int(fd)) {
					protectErr = fmt.Errorf("transport: SocketProtector denied TCP fd %d", fd)
				}
			}); err != nil {
				return err
			}
			return protectErr
		}
	}
	return d.DialContext(ctx, "tcp", addr)
}

// ResolveProtectedUDPAddr resolves host:port using a protected DNS transport when
// protector is provided so DNS lookups do not loop back into Android's VpnService TUN.
func ResolveProtectedUDPAddr(ctx context.Context, hostPort string, protector SocketProtector) (*net.UDPAddr, error) {
	return ResolveProtectedUDPAddrWithDNS(ctx, hostPort, protector, "")
}

// ResolveProtectedUDPAddrWithDNS resolves host:port using an optional bootstrapDNS server
// (for pre-connect whitelist resolution, e.g. "77.88.8.8" or "77.88.8.8:53") and optional
// SocketProtector so DNS queries bypass any active VpnService TUN.
func ResolveProtectedUDPAddrWithDNS(ctx context.Context, hostPort string, protector SocketProtector, bootstrapDNS string) (*net.UDPAddr, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	host, portStr, err := net.SplitHostPort(hostPort)
	if err != nil {
		return nil, fmt.Errorf("split host/port %q: %w", hostPort, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("invalid port %q", portStr)
	}
	if ip := net.ParseIP(host); ip != nil {
		return &net.UDPAddr{IP: ip, Port: port}, nil
	}

	dnsTarget := strings.TrimSpace(bootstrapDNS)
	if dnsTarget != "" {
		if _, _, splitErr := net.SplitHostPort(dnsTarget); splitErr != nil {
			dnsTarget = net.JoinHostPort(dnsTarget, "53")
		}
	}
	if protector == nil && dnsTarget == "" {
		return net.ResolveUDPAddr("udp", hostPort)
	}

	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(dialCtx context.Context, network, address string) (net.Conn, error) {
			target := address
			if dnsTarget != "" {
				target = dnsTarget
			}
			d := net.Dialer{Timeout: 4 * time.Second}
			if protector != nil {
				d.Control = func(_, _ string, rawConn syscall.RawConn) error {
					var protectErr error
					if err := rawConn.Control(func(fd uintptr) {
						if !protector(int(fd)) {
							protectErr = fmt.Errorf("transport: SocketProtector denied DNS fd %d", fd)
						}
					}); err != nil {
						return err
					}
					return protectErr
				}
			}
			return d.DialContext(dialCtx, network, target)
		},
	}

	ips, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		// Fallback to standard system resolver (e.g. Android netd bypassed socket).
		return net.ResolveUDPAddr("udp", hostPort)
	}
	for _, ip := range ips {
		if v4 := ip.IP.To4(); v4 != nil {
			return &net.UDPAddr{IP: v4, Port: port, Zone: ip.Zone}, nil
		}
	}
	for _, ip := range ips {
		return &net.UDPAddr{IP: ip.IP, Port: port, Zone: ip.Zone}, nil
	}
	return nil, fmt.Errorf("resolve %q: no IP addresses returned", host)
}
