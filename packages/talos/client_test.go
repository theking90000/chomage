package talos_test

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"

	"github.com/theking90000/chomage/packages/talos"
)

func TestClientUsesSuppliedConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, peer := net.Pipe()

	const identity = "node.invalid"
	client, err := talos.NewClient(ctx, conn, &tls.Config{ServerName: identity})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// Stop at the ClientHello. It must arrive on the pipe with the expected name.
	names := make(chan string, 1)
	server := tls.Server(peer, &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			names <- hello.ServerName
			return nil, net.ErrClosed
		},
	})
	go func() {
		defer peer.Close()
		defer close(names)
		_ = server.HandshakeContext(ctx)
	}()
	if _, err := client.Version(ctx); err == nil {
		t.Fatal("expected the aborted handshake to fail the RPC")
	}
	if name := <-names; name != identity {
		t.Fatalf("got TLS server name %q on the supplied connection, want %q", name, identity)
	}
}

func TestCloseBeforeFirstCall(t *testing.T) {
	conn, peer := net.Pipe()
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	client, err := talos.NewClient(t.Context(), conn, &tls.Config{ServerName: "node.invalid"})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected the unused connection to close without sending data, got %v", err)
	}
}
