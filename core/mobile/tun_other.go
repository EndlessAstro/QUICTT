//go:build !linux && !android

package mobile

import (
	"errors"
	"io"
)

func openDupTun(_ int) (io.ReadWriteCloser, error) {
	return nil, errors.New("mobile: AttachTun is only supported on Linux and Android")
}
