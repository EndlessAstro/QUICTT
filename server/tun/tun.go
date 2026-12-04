package tun

// Device abstracts a Layer-3 TUN network interface (real Linux /dev/net/tun or in-memory test device).
type Device interface {
	Name() string
	ReadPacket(buf []byte) (int, error)
	WritePacket(pkt []byte) (int, error)
	Close() error
}

// Config configures TUN interface creation.
type Config struct {
	Name          string
	Address       string
	CIDR          string
	MTU           int
	ManagedByNDMS bool // If true, Netcraze NDMS RCI sets IP, MSS clamping, and link up.
}
