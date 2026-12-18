package observe

import (
	"context"
	"errors"

	"github.com/theking90000/chomage/infrastructure/machines/internal/clients"
)

// Reject ambiguous identity evidence before encoding/json can merge
// duplicate fields or replace an earlier array of nodes or peers.
type memberReader struct {
	reader
	lostConnection bool
}

func (r *memberReader) talos(ctx context.Context, address string, args ...string) ([]byte, error) {
	b, err := r.reader.talos(ctx, address, args...)
	if err != nil {
		r.lostConnection = errors.Is(err, ErrRead)
		return nil, err
	}
	// Resource streams are checked in get and clients.Resources.
	if args[0] == "version" && !clients.UniqueStream(b) {
		return nil, errShape
	}
	return b, nil
}

func (r *memberReader) kube(ctx context.Context, path string) ([]byte, error) {
	b, err := r.reader.kube(ctx, path)
	if err == nil && (path == "/api/v1/nodes" || path == "/api/v1/namespaces/kube-system" || path == "/version") && !clients.UniqueStream(b) {
		return nil, errShape
	}
	return b, err
}
