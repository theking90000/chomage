// Package host provides filesystem operations for the CLI workstation.
package host

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

const (
	ChildFile   = "/dev/fd/3"
	SquashTools = "/opt/homebrew/bin/"
)

func RenameExclusive(dir int, from, to string) error {
	return unix.RenameatxNp(dir, from, dir, to, unix.RENAME_EXCL)
}

func ScratchBase() (string, error) {
	const base = "/Volumes/Chomage"
	var fs unix.Statfs_t
	var st unix.Stat_t
	if unix.Lstat(base, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 ||
		unix.Statfs(base, &fs) != nil || unix.ByteSliceToString(fs.Fstypename[:]) != "tmpfs" {
		return "", errors.New("mount tmpfs at /Volumes/Chomage with your user as owner and mode 0700")
	}
	return base, nil
}

func LayerFile() (*os.File, error) {
	base, err := ScratchBase()
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(base, "talos-layer-")
	if err != nil {
		return nil, err
	}
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Seal unlinks the empty file before writing and returns only a read-only descriptor.
func Seal(b []byte) (*os.File, error) {
	base, err := ScratchBase()
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(base, "chomage-client-")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := os.Open(f.Name())
	removeErr := os.Remove(f.Name())
	if err != nil {
		return nil, err
	}
	if removeErr != nil {
		r.Close()
		return nil, removeErr
	}
	if _, err = f.Write(b); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}
