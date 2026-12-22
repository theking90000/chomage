package recovery

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/theking90000/chomage/integrations/host"
	"golang.org/x/sys/unix"
)

var (
	errDestination = errors.New("use a clean absolute profile path under a trusted, user-owned directory without symlinks")
	errExisting    = errors.New("profile is incomplete, differs, or has unsafe ownership or permissions, recover to a fresh directory")
	errInstall     = errors.New("could not atomically install credentials, verify disk space and filesystem support")
)

const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC

// parentFD traverses one component at a time, keeping a stable directory fd
// through the final rename. Even an absolute symlink to a valid path is refused.
func parentFD(path string) (int, error) {
	fd, err := unix.Open("/", directoryFlags, 0)
	if err != nil {
		return -1, errDestination
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		next, e := unix.Openat(fd, part, directoryFlags, 0)
		if e == unix.ENOENT {
			e = unix.Mkdirat(fd, part, 0700)
			if e == nil {
				e = unix.Fsync(fd)
			}
			if e == nil || e == unix.EEXIST {
				next, e = unix.Openat(fd, part, directoryFlags, 0)
			}
		}
		_ = unix.Close(fd)
		if e != nil {
			return -1, errDestination
		}
		fd = next
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || (st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0) {
			_ = unix.Close(fd)
			return -1, errDestination
		}
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&0022 != 0 {
		_ = unix.Close(fd)
		return -1, errDestination
	}
	return fd, nil
}

func sameFile(dir int, base string, want []byte) bool {
	var before unix.Stat_t
	if unix.Fstatat(dir, base, &before, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG {
		return false
	}
	fd, err := unix.Openat(dir, base, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), base)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Dev != before.Dev || st.Ino != before.Ino ||
		st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Size != int64(len(want)) {
		return false
	}
	mode := st.Mode & 07777
	if mode != 0400 && mode != 0600 {
		return false
	}
	got, err := io.ReadAll(io.LimitReader(f, int64(len(want))+1))
	defer clear(got)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// An existing profile is a no-op only when every requested file is already
// present and private. Unrelated local files (such as grants) are never edited.
func existing(parent int, base string, files map[string][]byte) (bool, error) {
	fd, err := unix.Openat(parent, base, directoryFlags, 0)
	if err == unix.ENOENT {
		return false, nil
	}
	if err != nil {
		return false, errExisting
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != uint32(os.Geteuid()) || st.Mode&07777 != 0700 {
		return false, errExisting
	}
	for filename, data := range files {
		if !sameFile(fd, filename, data) {
			return false, errExisting
		}
	}
	return true, nil
}

func writeFile(dir int, base string, data []byte) error {
	fd, err := unix.Openat(dir, base, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return errInstall
	}
	f := os.NewFile(uintptr(fd), base)
	if n, err := f.Write(data); err != nil || n != len(data) || f.Sync() != nil {
		_ = f.Close()
		return errInstall
	}
	if f.Close() != nil {
		return errInstall
	}
	return nil
}

// Install publishes a complete private profile in one no-replace rename.
// Missing parent directories are created privately. Existing credentials
// cannot be overwritten, merged or replaced, including during concurrent runs.
func Install(dir string, files map[string][]byte) error {
	if !validFiles(files) {
		return errFiles
	}
	if !filepath.IsAbs(dir) || dir == "/" || filepath.Clean(dir) != dir || strings.ContainsRune(dir, 0) {
		return errDestination
	}
	parent, err := parentFD(filepath.Dir(dir))
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	name := filepath.Base(dir)
	if found, err := existing(parent, name, files); err != nil || found {
		return err
	}
	tmp := ".recovery-" + rand.Text()
	if err = unix.Mkdirat(parent, tmp, 0700); err != nil {
		return errInstall
	}
	fd, err := unix.Openat(parent, tmp, directoryFlags, 0)
	if err != nil {
		_ = unix.Unlinkat(parent, tmp, unix.AT_REMOVEDIR)
		return errInstall
	}
	defer unix.Close(fd)
	published := false
	defer func() {
		if !published {
			for base := range files {
				_ = unix.Unlinkat(fd, base, 0)
			}
			_ = unix.Unlinkat(parent, tmp, unix.AT_REMOVEDIR)
		}
	}()
	for base, data := range files {
		if err = writeFile(fd, base, data); err != nil {
			return err
		}
	}
	if ok, err := existing(parent, tmp, files); err != nil || !ok || unix.Fsync(fd) != nil {
		return errInstall
	}
	err = host.RenameExclusive(parent, tmp, name)
	if err == unix.EEXIST {
		if ok, e := existing(parent, name, files); ok && e == nil {
			return nil
		}
		return errExisting
	}
	if err != nil {
		return errInstall
	}
	published = true
	if unix.Fsync(parent) != nil {
		return errors.New("profile installed but directory durability unconfirmed, check storage before proceeding")
	}
	return nil
}
