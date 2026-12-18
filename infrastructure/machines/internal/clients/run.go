// Package clients holds the local process and decoding boundaries shared
// by the Talos maintenance, commissioning and network clients.
package clients

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/infrastructure/networking/operator"

	"golang.org/x/sys/unix"
)

var errClient = errors.New("local platform client failed")

// Seal exposes immutable credential bytes to a child on a Linux memfd.
// The original directory can be removed or replaced without redirecting them.
func Seal(b []byte) (*os.File, error) {
	fd, err := unix.MemfdCreate("chomage-client", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		return nil, errClient
	}
	f := os.NewFile(uintptr(fd), "client")
	if _, err = f.Write(b); err == nil {
		_, err = unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW|unix.F_SEAL_SEAL)
	}
	if err != nil {
		f.Close()
		return nil, errClient
	}
	return f, nil
}

type capture struct {
	data  bytes.Buffer
	limit int
}

func (w *capture) Write(p []byte) (int, error) {
	if len(p) > w.limit-w.data.Len() {
		return 0, errClient
	}
	return w.data.Write(p)
}

// Command is always a local executable. Credential and payload contents
// travel only on the inherited file descriptor and stdin, respectively.
type Command struct {
	Path                         string
	Profile                      *os.File
	OutputLimit, DiagnosticLimit int
}

// Run never includes arguments or child output in errors. Callers must
// check the exact acknowledgment on success and clear sensitive buffers.
func (c Command) Run(ctx context.Context, input []byte, args ...string) ([]byte, []byte, error) {
	if !filepath.IsAbs(c.Path) || c.OutputLimit < 1 || c.DiagnosticLimit < 1 || ctx.Err() != nil {
		return nil, nil, errors.Join(errClient, ctx.Err())
	}
	cmd := exec.CommandContext(ctx, c.Path, args...)
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	cmd.Env = []string{"HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent", "TALOSCONFIG=/dev/null", "KUBECONFIG=/dev/null", "PATH=/usr/bin:/bin", "LC_ALL=C"}
	if c.Profile != nil {
		cmd.Env = operator.Environment(ctx, cmd.Env)
		cmd.ExtraFiles = []*os.File{c.Profile}
	}
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out, diag := capture{limit: c.OutputLimit}, capture{limit: c.DiagnosticLimit}
	cmd.Stdout, cmd.Stderr = &out, &diag
	if cmd.Run() != nil || ctx.Err() != nil {
		clear(out.data.Bytes())
		clear(diag.data.Bytes())
		return nil, nil, errors.Join(errClient, ctx.Err())
	}
	return out.data.Bytes(), diag.data.Bytes(), nil
}
