//go:build linux

package tun

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"

	"golang.org/x/sys/unix"
)

type linuxDevice struct {
	name string
	file *os.File
}

// Open opens /dev/net/tun, attaches an IFF_TUN|IFF_NO_PI interface, and optionally assigns IP/MTU.
func Open(cfg Config) (Device, error) {
	if cfg.Name == "" {
		cfg.Name = "quictt0"
	}
	if cfg.MTU <= 0 {
		cfg.MTU = 1280
	}

	fd, err := unix.Open("/dev/net/tun", unix.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open /dev/net/tun: %w", err)
	}

	ifr, err := unix.NewIfreq(cfg.Name)
	if err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("ifreq(%s): %w", cfg.Name, err)
	}
	ifr.SetUint16(unix.IFF_TUN | unix.IFF_NO_PI)

	if err := unix.IoctlIfreq(fd, unix.TUNSETIFF, ifr); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("ioctl TUNSETIFF(%s): %w", cfg.Name, err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("set nonblock(%s): %w", cfg.Name, err)
	}

	actualName := ifr.Name()
	file := os.NewFile(uintptr(fd), "/dev/net/tun")

	if !cfg.ManagedByNDMS {
		if err := configureLinuxInterface(actualName, cfg); err != nil {
			_ = file.Close()
			return nil, err
		}
	} else {
		// Still ensure MTU matches QUICTT profile even when NDMS handles IP/UP/ACL.
		_ = exec.Command("ip", "link", "set", "dev", actualName, "mtu", strconv.Itoa(cfg.MTU)).Run()
	}

	return &linuxDevice{
		name: actualName,
		file: file,
	}, nil
}

func configureLinuxInterface(name string, cfg Config) error {
	cmds := [][]string{
		{"ip", "link", "set", "dev", name, "mtu", strconv.Itoa(cfg.MTU)},
	}
	if cfg.CIDR != "" {
		cmds = append(cmds, []string{"ip", "addr", "replace", cfg.CIDR, "dev", name})
	}
	cmds = append(cmds, []string{"ip", "link", "set", "dev", name, "up"})

	for _, args := range cmds {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			return fmt.Errorf("run %v: %w (%s)", args, err, string(out))
		}
	}
	return nil
}

func (d *linuxDevice) Name() string                      { return d.name }
func (d *linuxDevice) ReadPacket(b []byte) (int, error)  { return d.file.Read(b) }
func (d *linuxDevice) WritePacket(p []byte) (int, error) { return d.file.Write(p) }
func (d *linuxDevice) Close() error                      { return d.file.Close() }
