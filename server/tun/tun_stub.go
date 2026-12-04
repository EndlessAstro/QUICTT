//go:build !linux

package tun

import "errors"

// Open returns an error on non-Linux hosts; use MemoryDevice for unit/integration testing.
func Open(_ Config) (Device, error) {
	return nil, errors.New("tun: native TUN supported on Linux only; use MemoryDevice for tests")
}
