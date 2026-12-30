package main

import (
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"github.com/theking90000/chomage/applications/storage/config"
	"golang.org/x/sys/unix"
)

// Linux FS_IOC_GETFSUUID (_IOR(0x15, 0, struct fsuuid2)) on amd64 and arm64.
// Query the open mount itself so a stale hostPath cannot silently fall back
// to the machine's root filesystem when an external drive disappears.
func filesystemUUID(fd int) (string, error) {
	var info struct {
		Length uint8
		UUID   [16]byte
	}
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), 0x80111500, uintptr(unsafe.Pointer(&info)))
	if errno != 0 {
		return "", errno
	}
	if info.Length != 16 {
		return "", errors.New("expected a 16-byte filesystem UUID")
	}
	u := info.UUID
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[:4], u[4:6], u[6:8], u[8:10], u[10:]), nil
}

func prepare(root, relative, expected string) error {
	fd, err := unix.Open(root, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	uuid, err := filesystemUUID(fd)
	if err != nil {
		return fmt.Errorf("verify pool filesystem: %w", err)
	}
	if !strings.EqualFold(uuid, expected) {
		return errors.New("pool filesystem identity changed")
	}
	return makeDirectory(fd, relative)
}

// Resolve every component relative to a pinned directory. Never follow
// symlinks, descend into nested mounts, or modify existing permissions.
func makeDirectory(root int, relative string) error {
	if !config.ValidPath(relative) {
		return errors.New("unsafe directory path")
	}
	fd := root
	defer func() {
		if fd != root {
			unix.Close(fd)
		}
	}()
	how := unix.OpenHow{Flags: unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV}
	for _, name := range strings.Split(relative, "/") {
		next, err := unix.Openat2(fd, name, &how)
		if errors.Is(err, unix.ENOENT) {
			if err = unix.Mkdirat(fd, name, 0755); err != nil && !errors.Is(err, unix.EEXIST) {
				return err
			}
			next, err = unix.Openat2(fd, name, &how)
		}
		if err != nil {
			return err
		}
		if fd != root {
			unix.Close(fd)
		}
		fd = next
	}
	return nil
}
