//go:build linux || android

package mobile

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

func openDupTun(fd int) (io.ReadWriteCloser, error) {
	if fd < 0 {
		return nil, fmt.Errorf("mobile: invalid tun fd %d", fd)
	}
	dupFD, err := unix.Dup(fd)
	if err != nil {
		return nil, fmt.Errorf("mobile: dup tun fd: %w", err)
	}
	return os.NewFile(uintptr(dupFD), "quictt-tun"), nil
}
