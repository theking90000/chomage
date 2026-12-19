// Package profile connects the interactive operator to the encrypted recovery
// bundle. The only paths inside the checkout are public keys, policy and ciphertext.
package profile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"filippo.io/age"
	"golang.org/x/term"

	"github.com/theking90000/chomage/configuration/intent"
	"github.com/theking90000/chomage/integrations/recovery"
)

type lockbox struct {
	vault     *recovery.Vault
	recipient age.Recipient
	identity  age.Identity
}

func Home() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(dir) {
		return "", errors.New("set an absolute XDG_CONFIG_HOME")
	}
	return filepath.Join(dir, "chomage"), nil
}
func Directory(name string) (string, error) {
	d, err := Home()
	if err != nil || !intent.Name(name) {
		return "", errors.New("invalid profile location")
	}
	return filepath.Join(d, name), nil
}
func keyPath(name string) (string, error) {
	if key := os.Getenv("CHOMAGE_RECOVERY_IDENTITY"); key != "" {
		if !filepath.IsAbs(key) {
			return "", errors.New("CHOMAGE_RECOVERY_IDENTITY must be an absolute private file path")
		}
		return key, nil
	}
	root, err := Home()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, ".recovery-keys", name+".agekey"), nil
}

func outside(root, target string) error {
	r, err := filepath.Abs(root)
	if err != nil {
		return errors.New("invalid checkout path")
	}
	resolved, err := filepath.EvalSymlinks(r)
	if err != nil {
		return errors.New("cannot establish checkout root")
	}
	t := filepath.Clean(target)
	if !filepath.IsAbs(t) {
		return errors.New("absolute private location required")
	}
	// Resolve the closest existing parent before creating a private directory.
	for {
		if _, err = os.Lstat(t); err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) || t == "/" {
			return errors.New("invalid private parent directory")
		}
		t = filepath.Dir(t)
	}
	parent, err := filepath.EvalSymlinks(t)
	if err != nil || parent != t {
		return errors.New("symbolic links forbidden in private locations")
	}
	rel, err := filepath.Rel(resolved, target)
	if err != nil || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return errors.New("keep private recovery material outside the instance checkout")
	}
	return nil
}
func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return errors.New("cannot create private directory")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return errors.New("expected a mode 0700 private directory")
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Uid) != uint64(os.Geteuid()) {
		return errors.New("unexpected directory owner")
	}
	return nil
}
func read(path string, limit int, private bool) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("required file unavailable")
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > int64(limit) {
		return nil, errors.New("expected a regular, bounded file")
	}
	if private {
		st, ok := stat.Sys().(*syscall.Stat_t)
		if !ok || st.Nlink != 1 || uint64(st.Uid) != uint64(os.Geteuid()) || (stat.Mode().Perm() != 0600 && stat.Mode().Perm() != 0400) {
			return nil, errors.New("private credentials must be owned by this user with mode 0600 or 0400")
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit || int64(len(data)) != stat.Size() {
		return nil, errors.New("file changed while reading")
	}
	return data, nil
}
func exclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("unable to create a private file, preserving any existing copy")
	}
	n, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if n != len(data) || errors.Join(werr, serr, cerr) != nil {
		return errors.New("incomplete private file write")
	}
	return nil
}

// Explicit inputs work for both initialization and unlock. Only interactive
// creation asks for a second entry.
func password(confirm bool) ([]byte, error) {
	number := os.Getenv("CHOMAGE_PASSPHRASE_FD")
	if pass, ok := os.LookupEnv("CHOMAGE_PASSPHRASE"); ok {
		if number != "" {
			return nil, errors.New("set only one of CHOMAGE_PASSPHRASE and CHOMAGE_PASSPHRASE_FD")
		}
		if pass == "" {
			return nil, errors.New("CHOMAGE_PASSPHRASE is empty")
		}
		return []byte(pass), nil
	}
	if number != "" {
		fd, err := strconv.Atoi(number)
		if err != nil || fd < 3 || fd > 65535 {
			return nil, errors.New("invalid passphrase descriptor")
		}
		f := os.NewFile(uintptr(fd), "passphrase")
		if f == nil {
			return nil, errors.New("unavailable passphrase descriptor")
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, recovery.MaxPassphrase+2))
		if err != nil || len(b) > recovery.MaxPassphrase+1 {
			clear(b)
			return nil, errors.New("cannot read passphrase descriptor")
		}
		return bytes.TrimSuffix(b, []byte("\n")), nil
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, errors.New("use a terminal, CHOMAGE_PASSPHRASE or CHOMAGE_PASSPHRASE_FD")
	}
	defer tty.Close()
	prompt := func(question string) ([]byte, error) {
		fmt.Fprint(tty, question+" ")
		b, err := term.ReadPassword(int(tty.Fd()))
		fmt.Fprintln(tty)
		if err != nil {
			return nil, errors.New("private input interrupted")
		}
		return b, nil
	}
	pass, err := prompt("Master passphrase")
	if err != nil {
		return nil, err
	}
	if confirm {
		again, err := prompt("Confirm master passphrase")
		defer clear(again)
		if err != nil || !bytes.Equal(pass, again) {
			clear(pass)
			return nil, errors.New("passphrases did not match")
		}
	}
	return pass, nil
}
func keys(root, name, mode string, create bool) (lockbox, error) {
	if mode == "passphrase" {
		pass, err := password(create)
		if err != nil {
			return lockbox{}, err
		}
		defer clear(pass)
		recipient, id, err := recovery.Passphrase(pass)
		return lockbox{recipient: recipient, identity: id}, err
	}
	if mode != "key" {
		return lockbox{}, errors.New("choose key or passphrase for recovery")
	}
	path, err := keyPath(name)
	if err != nil {
		return lockbox{}, err
	}
	if err = outside(root, path); err != nil {
		return lockbox{}, err
	}
	if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) && create && os.Getenv("CHOMAGE_RECOVERY_IDENTITY") == "" {
		if err = privateDir(filepath.Dir(path)); err != nil {
			return lockbox{}, err
		}
		key, _, err := recovery.GenerateKey()
		if err != nil {
			return lockbox{}, err
		}
		defer clear(key)
		if err = exclusive(path, key); err != nil {
			return lockbox{}, err
		}
	}
	b, err := read(path, recovery.MaxIdentity, true)
	if err != nil {
		return lockbox{}, fmt.Errorf("provide the independent key with CHOMAGE_RECOVERY_IDENTITY, %w", err)
	}
	defer clear(b)
	id, err := recovery.Identity(b)
	if err != nil {
		return lockbox{}, err
	}
	recipient, err := recovery.Recipient(id)
	return lockbox{recipient: recipient, identity: id}, err
}
