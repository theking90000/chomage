package observe

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/theking90000/chomage/infrastructure/internal/clients"
)

type reader interface {
	talos(ctx context.Context, address, kind string) ([]byte, error)
	kube(ctx context.Context, path string) ([]byte, error)
}

var ErrRead = errors.New("read failed, check credentials and connectivity")
var ErrProfile = errors.New("credential file changed, stop and verify identities again")

const (
	serverQuery   = "server-version"
	firmwareQuery = "firmware"
	membersQuery  = "etcd-members"
)

// Reuse a single authenticated connection per endpoint during discovery.
type liveReader struct {
	Access
	endpoints map[string]*clients.Talos
}

func (a Access) reader() *liveReader { return &liveReader{a, make(map[string]*clients.Talos)} }
func (r *liveReader) close() {
	for _, c := range r.endpoints {
		c.Close()
	}
}

func (r *liveReader) talosEndpoint(ctx context.Context, node string) (*clients.Talos, error) {
	endpoint := node
	if r.talosHub != "" {
		endpoint = r.talosHub
	}
	raw, name, err := r.TalosClient()
	defer clear(raw)
	if err != nil {
		return nil, ErrProfile
	}
	t := r.endpoints[endpoint]
	if t == nil {
		t, err = clients.NewTalos(ctx, raw, name, endpoint)
		if err != nil {
			return nil, ErrProfile
		}
		r.endpoints[endpoint] = t
	}
	return t, nil
}

func (r *liveReader) talos(ctx context.Context, node, kind string) ([]byte, error) {
	t, err := r.talosEndpoint(ctx, node)
	if err != nil {
		return nil, err
	}
	var b []byte
	switch kind {
	case serverQuery:
		b, err = t.Server(ctx, node)
	case firmwareQuery:
		b, err = t.Firmware(ctx, node)
	case membersQuery:
		members, e := t.Members(ctx, node)
		if e != nil {
			return nil, ErrRead
		}
		b, err = json.Marshal(members)
	default:
		b, err = t.Resources(ctx, node, "", kind)
		if err != nil && !errors.Is(err, clients.ErrUnavailable) {
			return nil, errShape
		}
	}
	if err != nil {
		return nil, ErrRead
	}
	return b, nil
}
func (a Access) kube(ctx context.Context, path string) ([]byte, error) {
	return a.Kubernetes(ctx, "GET", path, nil, 16<<20)
}

func (a Access) Kubernetes(ctx context.Context, method, path string, body []byte, limit int64) ([]byte, error) {
	if a.native == nil {
		return nil, ErrProfile
	}
	if _, _, err := a.KubernetesProfile(); err != nil {
		return nil, err
	}
	client, err := a.native.kubernetes()
	if err != nil {
		return nil, err
	}
	return client.Request(ctx, method, path, body, limit)
}
