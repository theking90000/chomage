package resources

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/k3s-io/kine/pkg/drivers"
	"github.com/k3s-io/kine/pkg/drivers/memory"
	"github.com/k3s-io/kine/pkg/server"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"
	utilnet "k8s.io/apimachinery/pkg/util/net"
	"k8s.io/apiserver/pkg/server/egressselector"
	"k8s.io/apiserver/pkg/storage/storagebackend"
)

// Keep the upstream etcd client and route it to Kine's in-process memory
// backend. No storage socket or database file is exposed to other processes.
func startStorage(ctx context.Context, transport *storagebackend.TransportConfig) error {
	_, store, err := memory.New(ctx, &sync.WaitGroup{}, &drivers.Config{})
	if err != nil {
		return err
	}
	if err := store.Start(ctx); err != nil {
		return err
	}

	listener := bufconn.Listen(64 << 10)
	rpc := grpc.NewServer()
	// Use Kine's default watch notification interval and emulated etcd version.
	server.New(store, "http", 5*time.Second, "3.6.11").Register(rpc)
	context.AfterFunc(ctx, rpc.Stop)
	go rpc.Serve(listener)

	transport.ServerList = []string{"http://memory:2379"}
	transport.EgressLookup = func(egressselector.NetworkContext) (utilnet.DialFunc, error) {
		return func(ctx context.Context, _, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}, nil
	}
	return nil
}
