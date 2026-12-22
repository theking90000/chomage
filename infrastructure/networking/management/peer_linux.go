package management

import (
	"crypto/sha256"
	"fmt"
	"sync"
	"syscall"
)

// Two tunnels with one identity would compete for the peer's return traffic.
// A Linux abstract socket reserves a name across checkouts in this network
// namespace. It never listens, creates no file and disappears on process exit.
func lockRecoveryPeer(public string) (func(), error) {
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot create WireGuard recovery lock, %w", err)
	}
	name := fmt.Sprintf("@chomage-recovery-%x", sha256.Sum256([]byte(public)))
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: name}); err != nil {
		syscall.Close(fd)
		if err == syscall.EADDRINUSE {
			return nil, errPeerBusy
		}
		return nil, fmt.Errorf("cannot reserve WireGuard recovery peer, %w", err)
	}
	return sync.OnceFunc(func() { syscall.Close(fd) }), nil
}
