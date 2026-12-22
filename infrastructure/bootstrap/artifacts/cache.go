package artifacts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/theking90000/chomage/integrations/host"
	"golang.org/x/sys/unix"
)

const deadline = 5 * time.Minute

func trusted(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (st.Uid == 0 || int(st.Uid) == os.Geteuid()) && info.Mode().Perm()&0022 == 0
}

func safeFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && trusted(info) && info.Mode().Perm()&0111 == 0 &&
		info.Sys().(*syscall.Stat_t).Nlink == 1
}

// Walk each component without accepting a symlink, including when creating a
// missing descendant. Pin the final directory descriptor for all file access.
func cache(cacheDir string, create bool) (*os.Root, error) {
	path, err := filepath.Abs(cacheDir)
	if err != nil || cacheDir == "" || path == "/" {
		return nil, ErrCache
	}
	root, err := os.OpenRoot("/")
	if err != nil {
		return nil, ErrCache
	}
	parts := strings.Split(strings.TrimPrefix(filepath.Join(path, Version), "/"), "/")
	for i, part := range parts {
		info, err := root.Lstat(part)
		if errors.Is(err, os.ErrNotExist) && create {
			if err = root.Mkdir(part, 0700); err == nil || errors.Is(err, os.ErrExist) {
				info, err = root.Lstat(part)
			}
		}
		if err != nil || !info.IsDir() || i >= len(parts)-2 && !trusted(info) {
			root.Close()
			if !create && errors.Is(err, os.ErrNotExist) {
				return nil, os.ErrNotExist
			}
			return nil, ErrCache
		}
		next, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, ErrCache
		}
		opened, err := next.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, ErrCache
		}
		root = next
	}
	return root, nil
}

type cancellable struct {
	ctx context.Context
	src io.Reader
}

func (r cancellable) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.src.Read(p)
}

// An extra byte is enough to reject an oversized or unbounded response.
func transfer(ctx context.Context, a Asset, dst io.Writer, src io.Reader) error {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(cancellable{ctx, src}, a.Size+1))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		var pe *os.PathError
		if errors.As(err, &pe) {
			return ErrCache
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return ErrIntegrity
		}
		return ErrDownload
	}
	if n != a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return ErrIntegrity
	}
	return nil
}

// Open never downloads anything. It rechecks the exact size and hash, then
// returns the same descriptor rewound to offset zero. The caller closes it.
func Open(ctx context.Context, cacheDir string, a Asset) (*os.File, error) {
	if !a.pinned() {
		return nil, ErrUnpinned
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := cache(cacheDir, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return verified(ctx, root, a)
}

func verified(ctx context.Context, root *os.Root, a Asset) (*os.File, error) {
	info, err := root.Lstat(a.Name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil || !safeFile(info) {
		return nil, ErrCache
	}
	if info.Size() != a.Size {
		return nil, ErrIntegrity
	}
	f, err := root.OpenFile(a.Name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrCache
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		return nil, ErrCache
	}
	if err = transfer(ctx, a, io.Discard, f); err != nil {
		f.Close()
		return nil, err
	}
	after, err := root.Lstat(a.Name)
	if err != nil || !os.SameFile(opened, after) || after.Size() != a.Size || after.ModTime() != opened.ModTime() || !safeFile(after) {
		f.Close()
		return nil, ErrCache
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, ErrCache
	}
	return f, nil
}

func fetch(ctx context.Context, cacheDir string, a Asset, tr http.RoundTripper) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := cache(cacheDir, true)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := verified(ctx, root, a)
	if errors.Is(err, os.ErrNotExist) {
		if err = populate(ctx, root, a, tr); err != nil {
			return "", err
		}
		f, err = verified(ctx, root, a)
	}
	if err != nil {
		return "", err
	}
	path := f.Name()
	opened, statErr := f.Stat()
	named, nameErr := os.Lstat(path)
	if f.Close() != nil || statErr != nil || nameErr != nil || !os.SameFile(opened, named) {
		return "", ErrCache
	}
	return path, nil
}

func populate(ctx context.Context, root *os.Root, a Asset, tr http.RoundTripper) error {
	dir, err := root.Open(".")
	if err != nil {
		return ErrCache
	}
	defer dir.Close()
	tmp := ".partial-" + rand.Text()
	file, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ErrCache
	}
	defer file.Close()
	defer root.Remove(tmp)
	body, err := download(ctx, tr, a)
	if err != nil {
		return err
	}
	defer body.Close()
	if err = transfer(ctx, a, file, body); err != nil {
		return err
	}
	if file.Chmod(0400) != nil || file.Sync() != nil {
		return ErrCache
	}
	opened, statErr := file.Stat()
	staged, nameErr := root.Lstat(tmp)
	if file.Close() != nil || statErr != nil || nameErr != nil ||
		!os.SameFile(opened, staged) || !safeFile(staged) || staged.Size() != a.Size {
		return ErrCache
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Another process may have completed the same fetch. Never replace its
	// file. In either case the caller hashes the published bytes from disk.
	fd := int(dir.Fd())
	err = host.RenameExclusive(fd, tmp, a.Name)
	if errors.Is(err, unix.EEXIST) {
		return nil
	}
	if err != nil || dir.Sync() != nil {
		return ErrCache
	}
	return nil
}
