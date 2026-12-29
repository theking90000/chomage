package network

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"

	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/network/topology"
	"github.com/theking90000/chomage/packages/network/wireguard"
)

// Client borrows a member's device. Callers own only the connections they dial.
type Client struct {
	revision string
	device   *wireguard.Network
}

// Revision identifies the published view used for this device.
func (c *Client) Revision() string { return c.revision }

func (c *Client) DialTCP(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
	return c.device.DialTCP(ctx, dst)
}

func (c *Client) DialUDP(ctx context.Context, dst netip.AddrPort) (net.Conn, error) {
	return c.device.DialUDP(ctx, dst)
}

// Tunnel opens an independently authenticated session over this member's
// existing route. Closing it leaves the borrowed member device running.
func (c *Client) Tunnel(ctx context.Context, view View, key []byte) (*wireguard.Network, error) {
	return c.device.Tunnel(ctx, view, key)
}

type clientsKey struct{}

type clients struct {
	mu       sync.Mutex
	byMember map[string]*Client
}

// WithClients shares devices across rounds of one Resources inventory.
// Call release when the run ends. Cancellation also releases all devices.
func WithClients(ctx context.Context) (context.Context, func()) {
	pool := &clients{byMember: make(map[string]*Client)}
	stop := context.AfterFunc(ctx, pool.close)
	return context.WithValue(ctx, clientsKey{}, pool), func() {
		stop()
		pool.close()
	}
}

func (p *clients) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.byMember {
		c.device.Close()
	}
	p.byMember = nil
}

// ClientFromContext checks the caller's access to the current source key
// even when another caller already opened the device.
func ClientFromContext(ctx context.Context, member string) (*Client, error) {
	p, _ := ctx.Value(clientsKey{}).(*clients)
	if p == nil {
		return nil, errors.New("missing network.WithClients context")
	}
	// Serialize observation and replacement so an older observation cannot
	// replace a newer device. Connections use the device independently.
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.byMember == nil {
		return nil, net.ErrClosed
	}
	view, err := Current(ctx, member)
	if err != nil {
		return nil, err
	}
	key, err := credentials.Resolve(ctx, credentials.Ref{Name: view.Key})
	if err != nil {
		return nil, fmt.Errorf("resolve WireGuard Credential/%s: %w", view.Key, err)
	}
	defer clear(key)
	if c := p.byMember[member]; c != nil {
		if c.revision == view.Revision {
			raw, public, err := topology.ParsePrivateKey(key)
			clear(raw)
			if err != nil || public != view.PublicKey {
				return nil, fmt.Errorf("Credential/%s does not match the published WireGuard identity: %w", view.Key, ErrIncomplete)
			}
			return c, nil
		}
		// Release the old UDP listen port before binding its replacement.
		c.device.Close()
		delete(p.byMember, member)
	}
	device, err := wireguard.Open(view, key)
	if err != nil {
		return nil, fmt.Errorf("open WireGuard for NetworkMember/%s: %w", member, err)
	}
	c := &Client{revision: view.Revision, device: device}
	p.byMember[member] = c
	return c, nil
}
