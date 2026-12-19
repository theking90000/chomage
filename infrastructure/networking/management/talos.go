package management

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"

	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// gRPC reports both a bad certificate and a failed connection as
// Unavailable. Keep the identity failure distinct without parsing messages.
type probeCredentials struct {
	credentials.TransportCredentials
	mismatch atomic.Bool
}

func (p *probeCredentials) ClientHandshake(ctx context.Context, authority string, conn net.Conn) (net.Conn, credentials.AuthInfo, error) {
	c, info, err := p.TransportCredentials.ClientHandshake(ctx, authority, conn)
	var invalid *tls.CertificateVerificationError
	if errors.As(err, &invalid) {
		p.mismatch.Store(true)
	}
	return c, info, err
}

// Use a separate, read-only gRPC connection per candidate. Neither a TCP
// accept nor a completed TLS handshake establishes that Talos is serving.
func talosReadiness(cfg *tls.Config, targets destinations, direct dialer) readiness {
	return func(ctx context.Context, dst netip.AddrPort) (bool, error) {
		if dst.Port() != 50000 || !targets[dst.Addr()] {
			return false, errTransport
		}
		ip := dst.Addr().String()
		tc := cfg.Clone()
		tc.ServerName = ip
		creds := &probeCredentials{TransportCredentials: credentials.NewTLS(tc)}
		conn, err := grpc.NewClient("passthrough:///"+dst.String(), grpc.WithTransportCredentials(creds),
			grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithContextDialer(func(wait context.Context, _ string) (net.Conn, error) {
				return direct(wait, dst)
			}))
		if err != nil {
			return false, errTransport
		}
		defer conn.Close()
		res, err := machine.NewMachineServiceClient(conn).Version(client.WithNode(ctx, ip), &emptypb.Empty{})
		if creds.mismatch.Load() {
			return false, errors.New("Talos certificate does not verify for the declared private address and CA")
		}
		switch status.Code(err) {
		case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
			return false, nil
		case codes.OK:
		default:
			return false, errors.New("Talos version read rejected, verify client credentials and access")
		}
		if len(res.GetMessages()) != 1 {
			return false, errors.New("expected exactly one Talos response")
		}
		v := res.Messages[0]
		md := v.GetMetadata()
		if md.GetHostname() != "" && md.GetHostname() != ip || md.GetError() != "" || md.GetStatus() != nil ||
			v.GetVersion().GetTag() == "" || !v.GetFeatures().GetRbac() {
			return false, errors.New("unexpected Talos identity or version response, verify private node addresses and RBAC")
		}
		return true, nil
	}
}
