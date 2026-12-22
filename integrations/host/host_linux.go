// Package host provides filesystem operations for the CLI workstation.
package host

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

const (
	ChildFile   = "/proc/self/fd/3"
	SquashTools = "/usr/bin/"
)

func RenameExclusive(dir int, from, to string) error {
	return unix.Renameat2(dir, from, dir, to, unix.RENAME_NOREPLACE)
}

func ScratchBase() (string, error) {
	var fs unix.Statfs_t
	const base = "/dev/shm"
	if unix.Statfs(base, &fs) != nil || fs.Type != unix.TMPFS_MAGIC {
		return "", errors.New("a private temporary profile requires tmpfs at /dev/shm")
	}
	return base, nil
}

func LayerFile() (*os.File, error) {
	fd, err := unix.MemfdCreate("talos-layer", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "talos-layer"), nil
}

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
