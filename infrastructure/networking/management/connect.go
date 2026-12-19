package management

import (
	"bufio"
	"context"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

type bridgeKey struct{}
type dialer func(context.Context, netip.AddrPort) (net.Conn, error)

// Environment extends an already sanitized environment for a platform client.
// Never export the bridge process-wide or pass it to Git or artifact fetches.
func Environment(ctx context.Context, env []string) []string {
	if proxy, ok := ctx.Value(bridgeKey{}).(string); ok {
		return append(env, "HTTPS_PROXY="+proxy)
	}
	return env
}

func listen(ctx context.Context, hub netip.Addr, dial dialer) (context.Context, func(), error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return ctx, nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var active sync.WaitGroup
		defer active.Wait()
		slots := make(chan struct{}, 32)
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			select {
			case slots <- struct{}{}:
				active.Go(func() {
					defer func() { <-slots }()
					bridge(ctx, client, hub, dial)
				})
			default:
				client.Close()
			}
		}
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		l.Close()
		<-done
	})
	return context.WithValue(ctx, bridgeKey{}, "http://"+l.Addr().String()), stop, nil
}

// CONNECT carries the clients' original TLS streams unchanged. Accept only
// the two exact numeric destinations. Never resolve a name or route to a
// caller-selected address. TLS and mutual authentication stay end to end.
func bridge(ctx context.Context, client net.Conn, hub netip.Addr, dial dialer) {
	closeClient := sync.OnceFunc(func() { client.Close() })
	defer closeClient()
	defer context.AfterFunc(ctx, closeClient)()
	if client.SetDeadline(time.Now().Add(15*time.Second)) != nil {
		return
	}
	limit := &io.LimitedReader{R: client, N: 8192}
	reader := bufio.NewReader(limit)
	req, err := http.ReadRequest(reader)
	if err != nil || req.Method != http.MethodConnect || req.Host != req.RequestURI ||
		req.URL.Host != req.RequestURI || req.ContentLength != 0 || len(req.TransferEncoding) != 0 {
		return
	}
	dst, err := netip.ParseAddrPort(req.RequestURI)
	if err != nil || dst.String() != req.RequestURI || dst.Addr() != hub || (dst.Port() != 50000 && dst.Port() != 6443) {
		return
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	remote, err := dial(wait, dst)
	cancel()
	if err != nil {
		return
	}
	// A stalled peer can leave both relay directions blocked in the
	// tunnel. Closing only the local client would leave stop waiting.
	closeRemote := sync.OnceFunc(func() { remote.Close() })
	defer closeRemote()
	defer context.AfterFunc(ctx, closeRemote)()
	if _, err := io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil ||
		client.SetDeadline(time.Time{}) != nil {
		return
	}
	limit.N = math.MaxInt64 // Keep any TLS bytes buffered behind the header.
	var active sync.WaitGroup
	relay := func(to io.Writer, from io.Reader) {
		_, _ = io.Copy(to, from)
		closeClient()
		closeRemote()
	}
	active.Go(func() { relay(remote, reader) })
	active.Go(func() { relay(client, remote) })
	active.Wait()
}
