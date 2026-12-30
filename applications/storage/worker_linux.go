package main

import (
	"errors"
	"strings"

	"github.com/theking90000/chomage/applications/storage/config"
	"golang.org/x/sys/unix"
)

func prepare(root, relative string, create bool) error {
	fd, err := unix.Open(root, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return makeDirectory(fd, relative, create)
}

// Resolve every component relative to a pinned directory. Never follow
// symlinks, descend into nested mounts, or modify existing permissions.
func makeDirectory(root int, relative string, create bool) error {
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
		if create && errors.Is(err, unix.ENOENT) {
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
