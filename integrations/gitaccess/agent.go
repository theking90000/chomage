package gitaccess

import (
	"context"
	"errors"
	"net"
	"path/filepath"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Serve exactly one role for the lifetime of a single Git command. The
// private key stays in this process. OpenSSH selects it via its public file.
func serveKey(ctx context.Context, dir string, raw []byte) (string, func(), error) {
	key, err := ssh.ParseRawPrivateKey(raw)
	ring := agent.NewKeyring()
	if err != nil || ring.Add(agent.AddedKey{PrivateKey: key}) != nil {
		return "", nil, errors.New("invalid Git identity")
	}
	path := filepath.Join(dir, "sign")
	listener, err := net.Listen("unix", path)
	if err != nil {
		return "", nil, errors.New("cannot create private Git signing socket")
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			stop := context.AfterFunc(ctx, func() { c.Close() })
			_ = agent.ServeAgent(ring, c)
			stop()
			c.Close()
		}
	}()
	return path, func() {
		cancel()
		listener.Close()
		<-done
		ring.RemoveAll()
	}, nil
}
