package talos

import (
	"context"
	"crypto/tls"
	"errors"
	"net"

	"github.com/siderolabs/talos/pkg/machinery/api/machine"
	"github.com/siderolabs/talos/pkg/machinery/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/resolver"
	"google.golang.org/grpc/status"
)

type Client struct{ api *client.Client }

// The SDK always uses dns:/// for a single endpoint. Pass its service name
// through unresolved on this client so only the caller chooses a route.
type passthroughResolver struct{ resolver.Builder }

func (passthroughResolver) Scheme() string { return "dns" }

// NewClient calls dial on the first RPC and on reconnect. Each successful
// dial transfers a fresh connection to the client, which runs TLS over it.
// The caller must close the client.
func NewClient(ctx context.Context, auth *tls.Config, dial func(context.Context) (net.Conn, error)) (*Client, error) {
	if dial == nil || auth == nil {
		return nil, errors.New("Talos requires a dialer and TLS configuration")
	}
	if !auth.InsecureSkipVerify && auth.ServerName == "" {
		return nil, errors.New("Talos requires a TLS server name")
	}
	if auth.InsecureSkipVerify && auth.VerifyConnection == nil {
		return nil, errors.New("Talos requires server verification")
	}
	api, err := client.New(ctx,
		client.WithEndpoints("talos"),
		client.WithTLSConfig(auth),
		client.WithGRPCDialOptions(
			grpc.WithResolvers(passthroughResolver{resolver.Get("passthrough")}),
			grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return dial(ctx) }),
			grpc.WithNoProxy(),
			grpc.WithDisableRetry(),
		),
	)
	if err != nil {
		return nil, err
	}
	return &Client{api: api}, nil
}

func (c *Client) Close() error { return c.api.Close() }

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
	if err := Validate(data); err != nil {
		return err
	}
	reply, err := c.api.ApplyConfiguration(ctx, &machine.ApplyConfigurationRequest{
		Data: data, Mode: machine.ApplyConfigurationRequest_Mode(mode), DryRun: dryRun,
	})
	if err != nil {
		// The server may echo sensitive parts of the submitted configuration.
		return status.Error(status.Code(err), "Talos configuration request failed")
	}
	if len(reply.GetMessages()) != 1 {
		return errors.New("expected one Talos configuration response")
	}
	return nil
}
