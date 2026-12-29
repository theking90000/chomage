package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	core "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	adsapi "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kt "k8s.io/client-go/testing"
	"k8s.io/client-go/util/cert"
)

// This optional smoke test needs Helm, Envoy and free loopback ports 80/443.
func TestEnvoy(t *testing.T) {
	bin := os.Getenv("ENVOY_BIN")
	if bin == "" {
		t.Skip("set ENVOY_BIN to exercise the chart bootstrap")
	}
	backendServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "routed") }))
	defer backendServer.Close()
	port := backendServer.Listener.Addr().(*net.TCPAddr).Port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer listener.Close()
	host := "app.example.com"
	crt, key, err := cert.GenerateSelfSignedCertKey("*.example.com", []net.IP{net.ParseIP("127.0.0.1")}, nil)
	check(t, err)
	pair, err := tls.X509KeyPair(crt, key)
	check(t, err)
	server := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&pair)))
	defer server.Stop()
	c := client()
	c.PrependReactor("create", "tokenreviews", func(action kt.Action) (bool, runtime.Object, error) {
		request := action.(kt.CreateAction).GetObject().(*u.Unstructured)
		token, _, _ := u.NestedString(request.Object, "spec", "token")
		request.Object["status"] = object{"authenticated": token == "test-token", "user": object{"username": "system:serviceaccount:chomage-ingress:envoy", "extra": object{"authentication.kubernetes.io/node-name": []any{"test"}}}}
		return true, request, nil
	})
	snapshots := cache.NewSnapshotCache(false, cache.IDHash{}, nil)
	r := &reconciler{cache: snapshots}
	adsapi.RegisterAggregatedDiscoveryServiceServer(server, &ads{client: c, cache: snapshots, acks: &r.acks})
	go server.Serve(listener)
	b := backend{name: "test", targets: []object{{"endpoint": object{"address": socket("127.0.0.1", int32(port))}}}}
	m := machine{"127.0.0.1": {{host: host, secret: "shared/wildcard", tls: true, cert: crt, key: key, rules: []rule{{path: "/", backends: []backend{b}, weights: []int32{1}}}}}}
	first := &m["127.0.0.1"][0]
	first.rules = append([]rule{
		{path: "/missing", backends: []backend{{name: invalidBackend}}, weights: []int32{1}},
		{path: "/mixed", backends: []backend{b, {name: invalidBackend}}, weights: []int32{1, 1}},
	}, first.rules...)
	second := m["127.0.0.1"][0]
	second.host = "another.example.com"
	m["127.0.0.1"] = append(m["127.0.0.1"], second)
	snapshot, err := m.snapshot("test")
	check(t, err)
	check(t, snapshots.SetSnapshot(t.Context(), "test", snapshot))
	out, err := exec.Command("helm", "template", "test", "chart", "--set", "image=test").Output()
	check(t, err)
	_, config, ok := strings.Cut(string(out), "  envoy.yaml: |\n")
	if !ok {
		t.Fatal("missing bootstrap")
	}
	config, _, _ = strings.Cut(config, "\n---")
	dir := t.TempDir()
	config = strings.NewReplacer("/bootstrap/", dir+"/", "/identity/", dir+"/", "dns:///xds.chomage-ingress.svc:18000", listener.Addr().String()).Replace(config)
	for name, data := range map[string][]byte{"ca.pem": crt, "token": []byte("test-token"), "config.yaml": []byte(config)} {
		check(t, os.WriteFile(filepath.Join(dir, name), data, 0600))
	}
	cmd := exec.CommandContext(t.Context(), bin, "-c", dir+"/config.yaml", "--service-node", "test", "--service-cluster", "chomage", "--disable-hot-restart", "--concurrency", "1", "-l", "warning")
	// Force Envoy to reject the first listener update, then release the
	// socket. The same snapshot must recover without a tight resend loop.
	busy, err := net.Listen("tcp", "127.0.0.1:80")
	check(t, err)
	defer busy.Close()
	logs, err := os.CreateTemp(dir, "envoy-*.log")
	check(t, err)
	defer logs.Close()
	cmd.Stderr = io.MultiWriter(os.Stderr, logs)
	check(t, cmd.Start())
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	bindFailures := func() int {
		data, err := os.ReadFile(logs.Name())
		check(t, err)
		return strings.Count(string(data), "listener '127.0.0.1/http' failed to bind")
	}
	deadline := time.Now().Add(5 * time.Second)
	for bindFailures() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond)
	if n := bindFailures(); n != 1 {
		t.Fatalf("expected one failed bind before retry, got %d", n)
	}
	check(t, busy.Close())
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(crt)
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(pool, host)))
	check(t, err)
	defer conn.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := adsapi.NewAggregatedDiscoveryServiceClient(conn).StreamAggregatedResources(metadata.AppendToOutgoingContext(ctx, "authorization", "test-token"))
	check(t, err)
	check(t, stream.Send(&adsapi.DiscoveryRequest{Node: &core.Node{Id: "other"}, TypeUrl: "type.googleapis.com/envoy.config.listener.v3.Listener"}))
	if _, err := stream.Recv(); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("expected cross-node access denial, got %v", err)
	}
	httpClient := &http.Client{Timeout: time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{ServerName: host, RootCAs: pool}}}
	defer httpClient.CloseIdleConnections()
	for range 100 {
		req, err := http.NewRequest("GET", "https://127.0.0.1/", nil)
		check(t, err)
		req.Host = host
		resp, err := httpClient.Do(req)
		if err == nil {
			data, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			check(t, err)
			if string(data) == "routed" {
				if !r.programmed("test") {
					time.Sleep(100 * time.Millisecond)
					continue
				}
				statusFor := func(path string) int {
					req, err := http.NewRequest("GET", "https://127.0.0.1"+path, nil)
					check(t, err)
					req.Host = host
					res, err := httpClient.Do(req)
					check(t, err)
					defer res.Body.Close()
					_, err = io.Copy(io.Discard, res.Body)
					check(t, err)
					return res.StatusCode
				}
				if got := statusFor("/missing"); got != 500 {
					t.Fatalf("missing backend: %d", got)
				}
				counts := map[int]int{}
				for range 64 {
					counts[statusFor("/mixed")]++
				}
				if counts[200] == 0 || counts[500] == 0 || counts[200]+counts[500] != 64 {
					t.Fatal(counts)
				}
				other := &http.Client{Timeout: time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{ServerName: second.host, RootCAs: pool}}}
				defer other.CloseIdleConnections()
				req.Host = second.host
				shared, err := other.Do(req)
				check(t, err)
				shared.Body.Close()
				if shared.StatusCode != http.StatusOK || !shared.TLS.PeerCertificates[0].Equal(resp.TLS.PeerCertificates[0]) {
					t.Fatal("second hostname did not use shared wildcard")
				}
				req, err := http.NewRequest("GET", "http://127.0.0.1/path", nil)
				check(t, err)
				req.Host = host
				httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				resp, err := httpClient.Do(req)
				check(t, err)
				resp.Body.Close()
				if resp.StatusCode != 308 || resp.Header.Get("Location") != "https://"+host+"/path" {
					t.Fatalf("unexpected redirect %v", resp)
				}
				return
			}
			t.Fatalf("unexpected backend response: %s %s", resp.Status, data)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("no HTTPS response")
}
