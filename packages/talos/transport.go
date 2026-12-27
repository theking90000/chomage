package talos

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"

	"github.com/siderolabs/talos/pkg/machinery/client"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
	"google.golang.org/grpc"
)

var errTransport = errors.New("cannot establish the approved private Talos connection")

type session struct {
	*client.Client
	tunnel    *device.Device
	connected *atomic.Bool
	ca        []byte
}

func (s session) close() {
	s.Client.Close()
	s.tunnel.Close()
}

func matchesKey(private []byte, public string) bool {
	k, err := ecdh.X25519().NewPrivateKey(private)
	return err == nil && base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()) == public
}

// The only routable destination in this client is the selected node's API.
// Keep the socket and WireGuard keys local to this pass.
func (t target) connect(ctx context.Context, private []byte, localKey, remoteKey string, auth client.OptionFunc) (session, error) {
	local, err := netip.ParseAddr(t.from.Address)
	if err != nil || !matchesKey(private, localKey) {
		return session{}, errTransport
	}
	remote, err := netip.ParseAddr(t.node.Address)
	if err != nil || remote == local {
		return session{}, errTransport
	}
	key, err := base64.StdEncoding.Strict().DecodeString(remoteKey)
	if err != nil || len(key) != 32 || remoteKey == localKey {
		return session{}, errTransport
	}
	tun, stack, err := netstack.CreateNetTUN([]netip.Addr{local}, nil, 1420)
	if err != nil {
		return session{}, errTransport
	}
	wg := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	conf := fmt.Appendf(nil, "private_key=%x\npublic_key=%x\nendpoint=%s\nallowed_ip=%s/32\n", private, key, t.node.Endpoint, remote)
	defer clear(conf)
	if wg.IpcSetOperation(bytes.NewReader(conf)) != nil || wg.Up() != nil {
		wg.Close()
		return session{}, errTransport
	}
	dst := netip.AddrPortFrom(remote, 50000)
	connected := new(atomic.Bool)
	dial := func(ctx context.Context, address string) (net.Conn, error) {
		if address != dst.String() {
			return nil, errTransport
		}
		conn, err := stack.DialContextTCPAddrPort(ctx, dst)
		if err == nil {
			connected.Store(true)
		}
		return conn, err
	}
	api, err := client.New(ctx, auth, client.WithEndpoints(remote.String()),
		client.WithGRPCDialOptions(grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithContextDialer(dial)))
	if err != nil {
		wg.Close()
		return session{}, errTransport
	}
	return session{Client: api, tunnel: wg, connected: connected}, nil
}

func (t target) installed(ctx context.Context) (session, error) {
	// TODO: not designed. Obtain authenticated credential assignments for
	// t.from.Key and the Talos client profile through Resources. Accept only
	// selected versions for this principal, target and exclusive peer use.
	defer clear(clientProfile)
	defer clear(localPrivate)
	cfg, err := clientconfig.FromBytes(clientProfile)
	if err != nil || cfg == nil || len(cfg.Contexts) != 1 {
		return session{}, errTransport
	}
	c := cfg.Contexts[cfg.Context]
	if c == nil || c.ProxyURL != "" || c.Auth.Basic != nil || c.Auth.SideroV1 != nil || c.CA == "" || c.Crt == "" || c.Key == "" {
		return session{}, errTransport
	}
	ca, err := base64.StdEncoding.Strict().DecodeString(c.CA)
	if err != nil || len(ca) == 0 {
		return session{}, errTransport
	}
	s, err := t.connect(ctx, localPrivate, t.from.PublicKey, t.node.PublicKey, client.WithConfigContext(c))
	s.ca = ca
	return s, err
}

func (t target) temporaryPair(node, local string) bool {
	if node == local || node == t.node.PublicKey || local == t.node.PublicKey {
		return false
	}
	for _, peer := range t.node.Topology.Peers {
		if node == peer.PublicKey || local == peer.PublicKey {
			return false
		}
	}
	return true
}

// Maintenance serves a self-signed certificate. The unique, independently
// pinned WireGuard peer authenticates this boot. Reject certificate changes
// on every reconnect. Installed clients cannot select this transport.
func (t target) maintenance(ctx context.Context) (session, error) {
	// TODO: not designed. Recover the exact short-lived peer pair bound
	// to this authorized RAM boot, even after losing the local inventory.
	defer clear(bootPrivate)
	if !t.temporaryPair(bootNodePublic, bootClientPublic) {
		return session{}, errConflict
	}
	var mu sync.Mutex
	var cert []byte
	cfg := &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		mu.Lock()
		defer mu.Unlock()
		if len(cs.PeerCertificates) == 0 {
			return errTransport
		}
		if cert == nil {
			cert = bytes.Clone(cs.PeerCertificates[0].Raw)
		}
		if !bytes.Equal(cert, cs.PeerCertificates[0].Raw) {
			return errTransport
		}
		return nil
	}}
	return t.connect(ctx, bootPrivate, bootClientPublic, bootNodePublic, client.WithTLSConfig(cfg))
}
