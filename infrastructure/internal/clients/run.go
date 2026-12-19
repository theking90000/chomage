// Package clients holds the local process and decoding boundaries shared
// by the Talos commissioning and network clients.
package clients

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

var errClient = errors.New("local platform client failed")

// Seal exposes immutable credential bytes to a child on a Linux memfd.
// The original directory can be removed or replaced without redirecting them.
func Seal(b []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate("chomage-client", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, errClient
	}
	f := os.NewFile(uintptr(fd), "client")
	if _, err = f.Write(b); err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if err != nil {
		f.Close()
		return nil, errClient
	}
	return f, nil
}
