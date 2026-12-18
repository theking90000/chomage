package observe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/theking90000/chomage/infrastructure/networking/operator"
)

// Queries are assembled from constants and previously validated IP addresses.
type reader interface {
	talos(ctx context.Context, address string, args ...string) ([]byte, error)
	kube(ctx context.Context, path string) ([]byte, error)
}

var ErrRead = errors.New("read failed, check credentials and connectivity")
var ErrProfile = errors.New("credential file changed, stop and verify identities again")

type bounded struct{ bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if len(p) > 16<<20-b.Len() {
		return 0, errors.New("response exceeds size limit")
	}
	return b.Buffer.Write(p)
}

func (a Access) query(ctx context.Context, tool, path string, expected [32]byte, args ...string) ([]byte, error) {
	b, err := credential(path)
	defer clear(b)
	if err != nil || sha256.Sum256(b) != expected {
		return nil, ErrProfile
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, errors.New("local client unavailable")
	}
	cmd.Env = operator.Environment(ctx, []string{"LC_ALL=C", "TALOSCONFIG=" + a.talosPath, "KUBECONFIG=" + a.kubePath, "HOME=/nonexistent"})
	stdout := new(bounded)
	// Do not expose command output, stderr, credentials or command arguments on failure.
	cmd.Stdout = struct{ io.Writer }{stdout}
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return nil, ErrRead
	}
	return stdout.Bytes(), nil
}

func (a Access) talos(ctx context.Context, address string, args ...string) ([]byte, error) {
	endpoint := address
	if a.talosHub != "" {
		endpoint = a.talosHub
	}
	common := []string{"--talosconfig", a.talosPath, "--context", a.talosContext, "--endpoints", endpoint, "--nodes", address}
	return a.query(ctx, "talosctl", a.talosPath, a.talosHash, append(common, args...)...)
}
func (a Access) kube(ctx context.Context, path string) ([]byte, error) {
	return a.query(ctx, "kubectl-1.37", a.kubePath, a.kubeHash, "--kubeconfig", a.kubePath, "--context", a.kubeContext, "--request-timeout=10s", "get", "--raw", path)
}
