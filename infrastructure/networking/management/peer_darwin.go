package management

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Leave this empty file in place so every checkout locks the same inode.
// Closing the descriptor or exiting releases the lock, including after a crash.
func lockRecoveryPeer(public string) (func(), error) {
	name := fmt.Sprintf("chomage-recovery-%x.lock", sha256.Sum256([]byte(public)))
	f, err := os.OpenFile(filepath.Join("/private/tmp", name), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0644)
	if err != nil {
		return nil, fmt.Errorf("cannot create WireGuard recovery lock, %w", err)
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Size() != 0 {
		f.Close()
		return nil, errors.New("invalid WireGuard recovery lock")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errPeerBusy
		}
		return nil, fmt.Errorf("cannot reserve WireGuard recovery peer, %w", err)
	}
	return func() { f.Close() }, nil
}
