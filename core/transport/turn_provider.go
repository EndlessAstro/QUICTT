package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	neturl "net/url"
	"strings"
	"sync"
	"time"

	"github.com/pion/logging"
	"github.com/pion/transport/v5/stdnet"
	"github.com/pion/turn/v5"
)

// TurnCredentials holds temporary or static TURN relay credentials.
type TurnCredentials struct {
	URLs      []string
	Username  string
	Password  string
	ExpiresAt time.Time
}

// TurnCredentialsProvider supplies TURN relay credentials cleanly without coupling core
// to any specific signaling or third-party service.
type TurnCredentialsProvider interface {
	GetCredentials(ctx context.Context) (TurnCredentials, error)
}

// MultiTurnCredentialsProvider issues an independent credential set per stream.
// Relay services such as VK Calls limit parallel allocations on a single credential,
// so each stream in the pool must receive its own set. Providers that return static
// credentials only need to implement TurnCredentialsProvider.
type MultiTurnCredentialsProvider interface {
	TurnCredentialsProvider
	GetCredentialsForStream(ctx context.Context, streamID int) (TurnCredentials, error)
}

// StandardTurnProvider parses standard RFC 5766 turn://user:pass@host:port URIs.
type StandardTurnProvider struct {
	creds TurnCredentials
}

// NewStandardTurnProvider creates a TurnCredentialsProvider from one or more
// standard RFC 5766 / RFC 7065 TURN URIs (turn:// or turn:host:port?transport=udp).
func NewStandardTurnProvider(uris []string) (*StandardTurnProvider, error) {
	if len(uris) == 0 {
		return nil, errors.New("turn: at least one TURN URI is required")
	}
	var urls []string
	var user, pass string
	for _, raw := range uris {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		// Support RFC 7065 URIs without "//" such as turn:203.0.113.10:3478?transport=udp
		if strings.HasPrefix(lower, "turns:") && !strings.HasPrefix(lower, "turns://") {
			trimmed = "turns://" + trimmed[len("turns:"):]
		} else if strings.HasPrefix(lower, "turn:") && !strings.HasPrefix(lower, "turn://") {
			trimmed = "turn://" + trimmed[len("turn:"):]
		}
		u, err := neturl.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("turn: parse URI %q: %w", raw, err)
		}
		if u.Scheme != "turn" && u.Scheme != "turns" {
			return nil, fmt.Errorf("turn: unsupported scheme %q (want turn: / turn:// or turns://)", u.Scheme)
		}
		if u.Host == "" {
			return nil, fmt.Errorf("turn: missing host in %q", raw)
		}
		hostPort := u.Host
		if _, _, err := net.SplitHostPort(hostPort); err != nil {
			if u.Scheme == "turns" {
				hostPort = net.JoinHostPort(hostPort, "5349")
			} else {
				hostPort = net.JoinHostPort(hostPort, "3478")
			}
		}
		urls = append(urls, hostPort)
		if u.User != nil {
			if user == "" {
				user = u.User.Username()
			}
			if p, ok := u.User.Password(); ok && pass == "" {
				pass = p
			}
		}
	}
	if len(urls) == 0 {
		return nil, errors.New("turn: at least one valid TURN URI is required")
	}
	return &StandardTurnProvider{
		creds: TurnCredentials{
			URLs:     urls,
			Username: user,
			Password: pass,
		},
	}, nil
}

func (p *StandardTurnProvider) GetCredentials(_ context.Context) (TurnCredentials, error) {
	return p.creds, nil
}

// AllocateGate enforces a global minimum interval (>= 200ms) between TURN Allocate requests
// across parallel workers to prevent triggering relay quota rate-limits (RFC 5766 error 486).
type AllocateGate struct {
	mu       sync.Mutex
	interval time.Duration
	last     time.Time
}

func NewAllocateGate(interval time.Duration) *AllocateGate {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	return &AllocateGate{interval: interval}
}

func (g *AllocateGate) Wait(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	now := time.Now()
	wait := g.last.Add(g.interval).Sub(now)
	if wait > 0 {
		g.last = now.Add(wait)
	} else {
		g.last = now
		wait = 0
	}
	g.mu.Unlock()

	if wait == 0 {
		return nil
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type noopLoggerFactory struct{}

func (noopLoggerFactory) NewLogger(string) logging.LeveledLogger { return noopLogger{} }

type noopLogger struct{}

func (noopLogger) Trace(string)          {}
func (noopLogger) Tracef(string, ...any) {}
func (noopLogger) Debug(string)          {}
func (noopLogger) Debugf(string, ...any) {}
func (noopLogger) Info(string)           {}
func (noopLogger) Infof(string, ...any)  {}
func (noopLogger) Warn(string)           {}
func (noopLogger) Warnf(string, ...any)  {}
func (noopLogger) Error(string)          {}
func (noopLogger) Errorf(string, ...any) {}

type turnRelayCloser struct {
	relay  net.PacketConn
	client *turn.Client
	sock   io.Closer
}

func (c *turnRelayCloser) Close() error {
	var firstErr error
	if c.relay != nil {
		if err := c.relay.Close(); err != nil {
			firstErr = err
		}
	}
	if c.client != nil {
		c.client.Close()
	}
	if c.sock != nil {
		if err := c.sock.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// DialTURNRelay opens a UDP socket, authenticates with the TURN server, creates an allocation,
// and returns the relayed net.PacketConn ready for CreatePermission / traffic to peerAddr.
func DialTURNRelay(ctx context.Context, turnAddr string, creds TurnCredentials, peerAddr *net.UDPAddr, gate *AllocateGate) (net.PacketConn, io.Closer, error) {
	return DialTURNRelayProtected(ctx, turnAddr, creds, peerAddr, gate, nil)
}

// DialTURNRelayProtected behaves like DialTURNRelay while optionally protecting the underlying
// UDP socket and DNS lookup with SocketProtector (for Android VpnService).
func DialTURNRelayProtected(ctx context.Context, turnAddr string, creds TurnCredentials, peerAddr *net.UDPAddr, gate *AllocateGate, protector SocketProtector) (net.PacketConn, io.Closer, error) {
	return DialTURNRelayWithTransport(ctx, turnAddr, creds, peerAddr, gate, protector, "udp")
}

// DialTURNRelayWithTransport connects to a TURN server over either "udp" (default) or "tcp"
// (using turn.NewSTUNConn over TCP), protecting outbound sockets via protector when supplied.
func DialTURNRelayWithTransport(ctx context.Context, turnAddr string, creds TurnCredentials, peerAddr *net.UDPAddr, gate *AllocateGate, protector SocketProtector, transportProto string) (net.PacketConn, io.Closer, error) {
	return DialTURNRelayWithOptions(ctx, turnAddr, creds, peerAddr, gate, protector, transportProto, "")
}

// DialTURNRelayWithOptions connects to a TURN server over either "udp" (default) or "tcp",
// resolving the TURN server address with optional bootstrapDNS and protecting sockets via protector.
func DialTURNRelayWithOptions(ctx context.Context, turnAddr string, creds TurnCredentials, peerAddr *net.UDPAddr, gate *AllocateGate, protector SocketProtector, transportProto string, bootstrapDNS string) (net.PacketConn, io.Closer, error) {
	if err := gate.Wait(ctx); err != nil {
		return nil, nil, err
	}
	resolvedTurn := turnAddr
	if protector != nil || strings.TrimSpace(bootstrapDNS) != "" {
		if udpAddr, err := ResolveProtectedUDPAddrWithDNS(ctx, turnAddr, protector, bootstrapDNS); err == nil {
			resolvedTurn = udpAddr.String()
		}
	}

	var pktSock net.PacketConn
	var rawCloser io.Closer
	if strings.EqualFold(strings.TrimSpace(transportProto), "tcp") {
		tcpConn, err := DialProtectedTCP(ctx, resolvedTurn, protector)
		if err != nil {
			return nil, nil, fmt.Errorf("turn dial tcp: %w", err)
		}
		pktSock = turn.NewSTUNConn(tcpConn)
		rawCloser = tcpConn
	} else {
		udpSock, err := ListenProtectedPacket(ctx, protector)
		if err != nil {
			return nil, nil, fmt.Errorf("turn listen udp: %w", err)
		}
		// The TURN client reads through this socket; a bigger buffer keeps
		// relay bursts from being dropped before the reader is scheduled.
		_, _ = TunePacketBuffers(udpSock)
		pktSock = udpSock
		rawCloser = udpSock
	}

	var family turn.RequestedAddressFamily
	if peerAddr != nil && peerAddr.IP.To4() == nil {
		family = turn.RequestedAddressFamilyIPv6
	} else {
		family = turn.RequestedAddressFamilyIPv4
	}
	tc, err := turn.NewClient(&turn.ClientConfig{
		STUNServerAddr:         resolvedTurn,
		TURNServerAddr:         resolvedTurn,
		Conn:                   pktSock,
		Net:                    new(stdnet.Net),
		Username:               creds.Username,
		Password:               creds.Password,
		RequestedAddressFamily: family,
		LoggerFactory:          noopLoggerFactory{},
	})
	if err != nil {
		_ = rawCloser.Close()
		return nil, nil, fmt.Errorf("turn client: %w", err)
	}
	if err := tc.Listen(); err != nil {
		tc.Close()
		_ = rawCloser.Close()
		return nil, nil, fmt.Errorf("turn listen: %w", err)
	}
	relay, err := tc.AllocateWithContext(ctx)
	if err != nil {
		tc.Close()
		_ = rawCloser.Close()
		return nil, nil, fmt.Errorf("turn allocate: %w", err)
	}
	if peerAddr != nil {
		permAddr := peerAddr
		if v4 := peerAddr.IP.To4(); v4 != nil {
			permAddr = &net.UDPAddr{IP: v4, Port: peerAddr.Port}
		}
		if err := tc.CreatePermission(permAddr); err != nil {
			_ = relay.Close()
			tc.Close()
			_ = rawCloser.Close()
			return nil, nil, fmt.Errorf("turn permission: %w", err)
		}
	}
	return relay, &turnRelayCloser{relay: relay, client: tc, sock: rawCloser}, nil
}
