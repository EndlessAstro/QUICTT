package transport

import (
	"context"
	"fmt"
	"net"
	"strconv"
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
	if protector == nil {
		return net.ResolveUDPAddr("udp", hostPort)
	}

	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(dialCtx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{
				Control: func(_, _ string, rawConn syscall.RawConn) error {
					var protectErr error
					if err := rawConn.Control(func(fd uintptr) {
						if !protector(int(fd)) {
							protectErr = fmt.Errorf("transport: SocketProtector denied DNS fd %d", fd)
						}
					}); err != nil {
						return err
					}
					return protectErr
				},
			}
			return d.DialContext(dialCtx, network, address)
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
