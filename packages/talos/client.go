package talos

import (
	"context"
	"crypto/tls"
	"errors"
	"io/fs"
	"net"
	"sync/atomic"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
)

type Client struct {
	api     *client.Client
	conn    net.Conn
	claimed atomic.Bool
}

// The SDK always uses dns:/// for a single endpoint. Pass its service name
// through unresolved on this client so only the caller chooses a route.
type passthroughResolver struct{ resolver.Builder }

func (passthroughResolver) Scheme() string { return "dns" }

// NewClient takes ownership of an open connection on success. The first RPC
// starts TLS. Close the client even if no RPC is made. A lost connection
// requires a new client.
func NewClient(ctx context.Context, conn net.Conn, auth *tls.Config) (*Client, error) {
	if conn == nil || auth == nil {
		return nil, errors.New("Talos requires a connection and TLS configuration")
	}
	if !auth.InsecureSkipVerify && auth.ServerName == "" {
		return nil, errors.New("Talos requires a TLS server name")
	}
	if auth.InsecureSkipVerify && auth.VerifyConnection == nil {
		return nil, errors.New("Talos requires server verification")
	}
	c := &Client{conn: conn}
	api, err := client.New(ctx,
		client.WithEndpoints("talos"),
		client.WithTLSConfig(auth),
		client.WithGRPCDialOptions(
			grpc.WithResolvers(passthroughResolver{resolver.Get("passthrough")}),
			grpc.WithContextDialer(c.dial),
			grpc.WithIdleTimeout(0),
			grpc.WithNoProxy(),
			grpc.WithDisableRetry(),
		),
	)
	if err != nil {
		return nil, err
	}
	c.api = api
	return c, nil
}

// gRPC can ask for another connection after a failure. Hand it the stream once.
func (c *Client) dial(context.Context, string) (net.Conn, error) {
	if c.claimed.Swap(true) {
		return nil, net.ErrClosed
	}
	return c.conn, nil
}

func (c *Client) Close() error {
	// Until the first dial, gRPC has no connection to close.
	if !c.claimed.Swap(true) {
		return errors.Join(c.conn.Close(), c.api.Close())
	}
	return c.api.Close()
}

// Version returns the running Talos release tag reported by the peer.
func (c *Client) Version(ctx context.Context) (string, error) {
	reply, err := c.api.Version(ctx)
	if err != nil {
		return "", err
	}
	if len(reply.GetMessages()) != 1 || reply.Messages[0].GetVersion().GetTag() == "" {
		return "", errors.New("expected one Talos version")
	}
	return reply.Messages[0].Version.Tag, nil
}

type ApplyMode int32

const (
	Auto     ApplyMode = ApplyMode(machine.ApplyConfigurationRequest_AUTO)
	NoReboot ApplyMode = ApplyMode(machine.ApplyConfigurationRequest_NO_REBOOT)
)

// Apply sends the exact validated bytes. A successful response acknowledges
// the request. The caller must observe the resulting state separately.
func (c *Client) Apply(ctx context.Context, data []byte, mode ApplyMode, dryRun bool) error {
	if mode != Auto && mode != NoReboot {
		return errors.New("invalid Talos apply mode")
	}
	return c.apply(ctx, data, mode, dryRun, nil)
}

// Trial asks Talos to roll back a live-only edit even if the caller disappears.
func (c *Client) Trial(ctx context.Context, data []byte, ttl time.Duration, dryRun bool) error {
	if ttl <= 0 {
		return errors.New("invalid trial timeout")
	}
	return c.apply(ctx, data, ApplyMode(machine.ApplyConfigurationRequest_TRY), dryRun, durationpb.New(ttl))
}

func (c *Client) apply(ctx context.Context, data []byte, mode ApplyMode, dryRun bool, ttl *durationpb.Duration) error {
	if err := Validate(data); err != nil {
		return err
	}
	reply, err := c.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{
		TryModeTimeout: ttl,
		Data:           data, Mode: machine.ApplyConfigurationRequest_Mode(mode), DryRun: dryRun,
	})
	if err != nil {
		// The server may echo sensitive parts of the submitted configuration.
		switch status.Code(err) {
		case codes.PermissionDenied, codes.Unauthenticated:
			return fs.ErrPermission
		case codes.InvalidArgument, codes.FailedPrecondition:
			return fs.ErrInvalid
		}
		return status.Error(status.Code(err), "Talos configuration request failed")
	}
	if len(reply.GetMessages()) != 1 || reply.Messages[0] == nil {
		return errors.New("expected one Talos configuration response")
	}
	m := reply.Messages[0]
	if m.Metadata.GetError() != "" || m.Metadata.GetStatus() != nil || len(m.Warnings) != 0 ||
		mode != Auto && ApplyMode(m.Mode) != mode {
		return errors.New("Talos did not confirm the requested configuration mode without warnings")
	}
	return nil
}
