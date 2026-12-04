package tun

import (
	"errors"
	"io"
	"sync"
)

// MemoryDevice is an in-memory TUN Device for cross-platform testing without root privileges.
// Packets written by the server via WritePacket can be read via ReadUplinkFromTUN;
// packets injected via InjectDownlinkToTUN are returned by ReadPacket.
type MemoryDevice struct {
	name     string
	uplink   chan []byte
	downlink chan []byte
	closed   chan struct{}
	once     sync.Once
}

// NewMemoryDevice creates a buffered in-memory TUN Device.
func NewMemoryDevice(name string, bufSize int) *MemoryDevice {
	if name == "" {
		name = "memtun0"
	}
	if bufSize <= 0 {
		bufSize = 64
	}
	return &MemoryDevice{
		name:     name,
		uplink:   make(chan []byte, bufSize),
		downlink: make(chan []byte, bufSize),
		closed:   make(chan struct{}),
	}
}

func (m *MemoryDevice) Name() string { return m.name }

func (m *MemoryDevice) ReadPacket(buf []byte) (int, error) {
	select {
	case <-m.closed:
		return 0, io.EOF
	case pkt := <-m.downlink:
		n := copy(buf, pkt)
		if n < len(pkt) {
			return n, io.ErrShortBuffer
		}
		return n, nil
	}
}

func (m *MemoryDevice) WritePacket(pkt []byte) (int, error) {
	select {
	case <-m.closed:
		return 0, errors.New("tun: closed")
	default:
	}
	cp := append([]byte(nil), pkt...)
	select {
	case <-m.closed:
		return 0, errors.New("tun: closed")
	case m.uplink <- cp:
		return len(pkt), nil
	}
}

// ReadUplinkFromTUN pops a packet written by the server daemon (test helper).
func (m *MemoryDevice) ReadUplinkFromTUN() ([]byte, bool) {
	select {
	case <-m.closed:
		return nil, false
	case pkt := <-m.uplink:
		return pkt, true
	}
}

// InjectDownlinkToTUN injects a packet from the OS network into the server daemon (test helper).
func (m *MemoryDevice) InjectDownlinkToTUN(pkt []byte) {
	cp := append([]byte(nil), pkt...)
	select {
	case <-m.closed:
	case m.downlink <- cp:
	}
}

func (m *MemoryDevice) Close() error {
	m.once.Do(func() {
		close(m.closed)
	})
	return nil
}
