package talos

import (
	"context"
	"errors"
	"os"

	"github.com/siderolabs/talos/pkg/machinery/client"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"go.yaml.in/yaml/v4"
	"google.golang.org/grpc"
)

type talosconfigFileKey struct{}

// WithTalosconfigFile supplies the operator's mounted Talos ServiceAccount.
func WithTalosconfigFile(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, talosconfigFileKey{}, path)
}

// ClientFromContext reads the current projection so new clients follow certificate
// rotation. The caller must close the client after each reconciliation.
func ClientFromContext(ctx context.Context) (*Client, error) {
	path, _ := ctx.Value(talosconfigFileKey{}).(string)
	if path == "" {
		return nil, errors.New("missing Talos ServiceAccount in context")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var cfg clientconfig.Config
	if err := yaml.NewDecoder(file).Decode(&cfg); err != nil {
		return nil, errors.New("invalid Talos ServiceAccount configuration")
	}
	account := cfg.Contexts[cfg.Context]
	if account == nil || account.CA == "" || account.Crt == "" || account.Key == "" {
		return nil, errors.New("missing Talos ServiceAccount credentials")
	}
	api, err := client.New(ctx,
		client.WithEndpoints("talos.default:50000"),
		client.WithConfigContext(&clientconfig.Context{CA: account.CA, Crt: account.Crt, Key: account.Key}),
		client.WithGRPCDialOptions(grpc.WithNoProxy()),
	)
	if err != nil {
		return nil, errors.New("cannot initialize Talos ServiceAccount client")
	}
	return &Client{api: api}, nil
}
