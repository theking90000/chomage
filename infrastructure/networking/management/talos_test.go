package management

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/api/common"
	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

type versionServer struct {
	machine.UnimplementedMachineServiceServer
	ip    string
	stall bool
	read  atomic.Bool
}

func (s *versionServer) Version(ctx context.Context, _ *emptypb.Empty) (*machine.VersionResponse, error) {
	s.read.Store(true)
	if s.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &machine.VersionResponse{Messages: []*machine.Version{{
		Metadata: &common.Metadata{Hostname: s.ip}, Version: &machine.VersionInfo{Tag: "v1.14.8"}, Features: &machine.FeaturesInfo{Rbac: true},
	}}}, nil
}

// Issue a temporary certificate usable only on the designated test addresses.
func testTLS(t *testing.T, ips ...string) *tls.Config {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := x509.Certificate{DNSNames: []string{"kubernetes.default.svc"}, SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	for _, ip := range ips {
		cert.IPAddresses = append(cert.IPAddresses, net.ParseIP(ip))
	}
	raw, err := x509.CreateCertificate(rand.Reader, &cert, &cert, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}, RootCAs: pool, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}
}

func TestSelectSurvivingControlPlane(t *testing.T) {
	c := gatewayFixture()
	const a, b = "10.68.0.1", "10.68.0.2"
	targets := destinations{netip.MustParseAddr(a): true, netip.MustParseAddr(b): true}
	tlsConfig := testTLS(t, a, b)
	listeners := map[string]*bufconn.Listener{}
	stalled := &versionServer{ip: a, stall: true}
	for _, svc := range []*versionServer{stalled, {ip: b}} {
		l := bufconn.Listen(1 << 16)
		server := grpc.NewServer(grpc.Creds(credentials.NewTLS(tlsConfig)))
		machine.RegisterMachineServiceServer(server, svc)
		go server.Serve(l)
		t.Cleanup(server.Stop)
		listeners[svc.ip] = l
	}
	dial := func(ctx context.Context, addr netip.AddrPort) (net.Conn, error) {
		l := listeners[addr.Addr().String()]
		if l == nil || addr.Port() != 50000 {
			t.Error("unauthorized destination", addr)
			return nil, io.EOF
		}
		return l.DialContext(ctx)
	}
	ctx := context.WithValue(t.Context(), talosKey{}, talosReadiness(tlsConfig, targets, dial))
	if name, err := Select(ctx, c, 50000); err != nil || name != "b" || !stalled.read.Load() {
		t.Fatal("stalled authenticated read prevented failover", name, err)
	}
	// A TLS identity failure must not be presented as a simple outage.
	bad := context.WithValue(t.Context(), talosKey{}, talosReadiness(testTLS(t, b), targets, dial))
	if _, err := Select(bad, c, 50000); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatal("missing TLS identity failure", err)
	}
	down := context.WithValue(t.Context(), talosKey{}, talosReadiness(tlsConfig, targets, func(context.Context, netip.AddrPort) (net.Conn, error) { return nil, io.EOF }))
	if _, err := Select(down, c, 50000); err == nil || !strings.Contains(err.Error(), "no authenticated Talos") {
		t.Fatal("missing observation", err)
	}
}
