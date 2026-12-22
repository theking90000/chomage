package management

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/theking90000/chomage/integrations/host"
)

// Keep the empty file on tmpfs so every checkout locks the same inode.
// Closing the descriptor or exiting releases the lock, including after a crash.
func lockRecoveryPeer(public string) (func(), error) {
	base, err := host.ScratchBase()
	if err != nil {
		return nil, err
	}
	name := fmt.Sprintf("recovery-%x.lock", sha256.Sum256([]byte(public)))
	f, err := os.OpenFile(filepath.Join(base, name), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, fmt.Errorf("cannot create WireGuard recovery lock, %w", err)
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
