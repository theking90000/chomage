package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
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
	xds "github.com/envoyproxy/go-control-plane/pkg/resource/v3"
	"github.com/envoyproxy/go-control-plane/pkg/server/stream/v3"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kt "k8s.io/client-go/testing"
	"k8s.io/client-go/util/cert"
	"k8s.io/utils/ptr"
	gw "sigs.k8s.io/gateway-api/apis/v1"
)

// This optional smoke test needs Helm, Envoy and free loopback ports 80/443 and 18081 (TCP and UDP), plus TCP 18443.
func TestEnvoy(t *testing.T) {
	bin := os.Getenv("ENVOY_BIN")
	if bin == "" {
		t.Skip("set ENVOY_BIN to exercise the chart bootstrap")
	}
	uploadStarted := make(chan struct{}, 1)
	backendServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/upload" {
			if _, err := io.ReadFull(req.Body, make([]byte, 1)); err == nil {
				uploadStarted <- struct{}{}
			}
			io.Copy(io.Discard, req.Body)
			return
		}
		if req.URL.Path == "/slow" {
			time.Sleep(250 * time.Millisecond)
		}
		if req.URL.Path == "/split" {
			fmt.Fprintf(w, "%s/%s/%s", req.Host, req.Header.Get("X-Rule"), req.Header.Get("X-Backend"))
			return
		}
		if req.Host == "internal.example.com" {
			w.Header().Set("X-Remove", "old")
			fmt.Fprint(w, req.RequestURI, " ", req.Header.Get("X-Test"))
			return
		}
		fmt.Fprint(w, "routed")
	}))
	defer backendServer.Close()
	port := backendServer.Listener.Addr().(*net.TCPAddr).Port
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	defer listener.Close()
	host := "app.example.com"
	// A 239-byte wildcard exercises the HTTPS hostname limit. Case-insensitive
	// RE2 matching of 'k' also includes the Unicode Kelvin sign.
	longSuffix := strings.Repeat(strings.Repeat("k", 59)+".", 3) + strings.Repeat("k", 57)
	crt, key, err := cert.GenerateSelfSignedCertKey("*.example.com", []net.IP{net.ParseIP("127.0.0.1")}, []string{"*." + longSuffix})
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
	m := machine{"127.0.0.1": {{host: host, secret: "shared/wildcard", tls: true, leaf: pair.Leaf, cert: crt, key: key, rules: []rule{{path: "/", backends: []backend{b}, weights: []int32{1}}}}}}
	first := &m["127.0.0.1"][0]
	canary := b
	canary.name = "canary"
	canary.filters = backendTestFilters()
	conditional, ok := (rule{backends: []backend{{name: invalidBackend}}, weights: []int32{1}}).requestMatch(exactConditions())
	if !ok {
		t.Fatal("invalid match")
	}
	pattern, ok := (rule{backends: []backend{{name: invalidBackend}}, weights: []int32{1}}).requestMatch(regexConditions())
	if !ok {
		t.Fatal("invalid regex")
	}
	// Include a negated class and repeated ranges near the admission limit
	// in the same listener as the ordinary routes.
	edgeMatch := regexConditions()
	*edgeMatch.Path.Value = `/files/[^/]+/[0-9]{18}`
	edgeRule, ok := (rule{backends: []backend{{name: invalidBackend}}, weights: []int32{1}}).requestMatch(edgeMatch)
	if !ok {
		t.Fatal("valid bounded regex rejected")
	}
	first.rules = append([]rule{
		edgeRule,
		pattern,
		{path: "/upload", backendTimeout: 100 * time.Millisecond, backends: []backend{b}, weights: []int32{1}},
		{path: "/slow", timeout: 50 * time.Millisecond, backends: []backend{b}, weights: []int32{1}},
		conditional,
		{path: "/split", backends: []backend{b, canary}, weights: []int32{1, 1}, filters: []gw.HTTPRouteFilter{
			{Type: gw.HTTPRouteFilterRequestHeaderModifier, RequestHeaderModifier: &gw.HTTPHeaderFilter{Set: []gw.HTTPHeader{{Name: "X-Rule", Value: "all"}}}},
		}},
		{path: "/api", backends: []backend{b}, weights: []int32{1}, filters: []gw.HTTPRouteFilter{
			{Type: gw.HTTPRouteFilterURLRewrite, URLRewrite: &gw.HTTPURLRewriteFilter{Hostname: ptr.To(gw.PreciseHostname("internal.example.com")), Path: &gw.HTTPPathModifier{Type: gw.PrefixMatchHTTPPathModifier, ReplacePrefixMatch: ptr.To("/")}}},
			{Type: gw.HTTPRouteFilterRequestHeaderModifier, RequestHeaderModifier: &gw.HTTPHeaderFilter{Set: []gw.HTTPHeader{{Name: "X-Test", Value: "%REQ(Authorization)%"}}}},
			{Type: gw.HTTPRouteFilterResponseHeaderModifier, ResponseHeaderModifier: &gw.HTTPHeaderFilter{Add: []gw.HTTPHeader{{Name: "X-Added", Value: "yes"}}, Remove: []string{"X-Remove"}}},
		}},
		{path: "/old", filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{
			Hostname: ptr.To(gw.PreciseHostname("new.example.com")), Port: ptr.To(gw.PortNumber(8443)), StatusCode: ptr.To(307),
			Path: &gw.HTTPPathModifier{Type: gw.FullPathHTTPPathModifier, ReplaceFullPath: ptr.To("/new")},
		}}}},
		{path: "/move", filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{
			Scheme: ptr.To("http"), Path: &gw.HTTPPathModifier{Type: gw.PrefixMatchHTTPPathModifier, ReplacePrefixMatch: ptr.To("/new/")},
		}}}},
		{path: "/missing", backends: []backend{{name: invalidBackend}}, weights: []int32{1}},
		{path: "/mixed", backends: []backend{b, {name: invalidBackend}}, weights: []int32{1, 1}},
	}, first.rules...)
	second := m["127.0.0.1"][0]
	second.host = "another.example.com"
	second.rules = []rule{{path: "/second", backends: []backend{b}, weights: []int32{1}}}
	catchAll := second
	catchAll.host = "*.example.com"
	longWildcard := second
	longWildcard.host = "*." + longSuffix
	exact := second
	exact.host, exact.secret = "exact.example.com", "shared/exact"
	exact.cert, exact.key, err = cert.GenerateSelfSignedCertKey(exact.host, nil, nil)
	check(t, err)
	exactPair, err := tls.X509KeyPair(exact.cert, exact.key)
	check(t, err)
	exact.leaf = exactPair.Leaf
	poolExact := x509.NewCertPool()
	poolExact.AppendCertsFromPEM(exact.cert)
	wildcard := site{host: "*.redirect.test", rules: []rule{
		{path: "/custom", filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{Port: ptr.To(gw.PortNumber(8080))}}}},
		{path: "/secure", filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{Scheme: ptr.To("https")}}}},
		{path: "/", filters: []gw.HTTPRouteFilter{{Type: gw.HTTPRouteFilterRequestRedirect, RequestRedirect: &gw.HTTPRequestRedirectFilter{Path: &gw.HTTPPathModifier{Type: gw.FullPathHTTPPathModifier, ReplaceFullPath: ptr.To("/new")}}}}},
	}}
	m["127.0.0.1"] = append(m["127.0.0.1"], second, exact, catchAll, longWildcard, wildcard)
	echo, err := net.ListenPacket("udp", "127.0.0.1:0")
	check(t, err)
	defer echo.Close()
	go func() {
		buf := make([]byte, 64)
		n, addr, err := echo.ReadFrom(buf)
		if err == nil {
			echo.WriteTo(buf[:n], addr)
		}
	}()
	udp := backend{name: "echo", targets: []object{{"endpoint": object{"address": socket("127.0.0.1", int32(echo.LocalAddr().(*net.UDPAddr).Port))}}}}
	m["127.0.0.1"] = append(m["127.0.0.1"],
		site{transport: "TCP", port: 18081, rules: []rule{{backends: []backend{b}}}},
		site{transport: "UDP", port: 18081, rules: []rule{{backends: []backend{udp}}}})
	// Only the upstream has the certificate for example.com.
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) { fmt.Fprint(w, req.TLS.ServerName) }))
	defer upstream.Close()
	upstreamPort := int32(upstream.Listener.Addr().(*net.TCPAddr).Port)
	passthrough := backend{name: "passthrough", targets: []object{{"endpoint": object{"address": socket("127.0.0.1", upstreamPort)}}}}
	for _, port := range []int32{443, 18443} {
		m["127.0.0.1"] = append(m["127.0.0.1"], site{transport: "TCP", sni: []string{"example.com"}, port: port, rules: []rule{{backends: []backend{passthrough}}}})
	}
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
	httpClient := &http.Client{Timeout: time.Second, Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{ServerName: host, RootCAs: pool}}}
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
				roots := x509.NewCertPool()
				roots.AddCert(upstream.Certificate())
				client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{ServerName: "example.com", RootCAs: roots}}}
				defer client.CloseIdleConnections()
				for _, port := range []string{"443", "18443"} {
					res, err := client.Get("https://127.0.0.1:" + port + "/")
					check(t, err)
					got, err := io.ReadAll(res.Body)
					res.Body.Close()
					check(t, err)
					if string(got) != "example.com" {
						t.Fatal("upstream did not receive SNI", port)
					}
				}
				tcp, err := httpClient.Get("http://127.0.0.1:18081/")
				check(t, err)
				tcpBody, err := io.ReadAll(tcp.Body)
				tcp.Body.Close()
				check(t, err)
				if string(tcpBody) != "routed" {
					t.Fatal("TCP forwarding failed")
				}
				datagram, err := net.Dial("udp", "127.0.0.1:18081")
				check(t, err)
				defer datagram.Close()
				check(t, datagram.SetDeadline(time.Now().Add(2*time.Second)))
				_, err = datagram.Write([]byte("ping"))
				check(t, err)
				buf := make([]byte, 64)
				n, err := datagram.Read(buf)
				check(t, err)
				if string(buf[:n]) != "ping" {
					t.Fatal("UDP forwarding failed")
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
				httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				req.URL.Path = "/split"
				seen := map[string]bool{}
				for range 64 {
					res, err := httpClient.Do(req)
					check(t, err)
					data, err := io.ReadAll(res.Body)
					res.Body.Close()
					check(t, err)
					seen[string(data)+"/"+res.Header.Get("X-Selected")] = true
				}
				if len(seen) != 2 || !seen[host+"/all//"] || !seen["canary.example.com/all/canary/yes"] {
					t.Fatal(seen)
				}
				req.URL.Path, req.URL.RawQuery = "/api/users", "page=1"
				req.Header.Set("X-Test", "old")
				filtered, err := httpClient.Do(req)
				check(t, err)
				body, err := io.ReadAll(filtered.Body)
				filtered.Body.Close()
				check(t, err)
				if string(body) != "/users?page=1 %REQ(Authorization)%" || filtered.Header.Get("X-Added") != "yes" || filtered.Header.Get("X-Remove") != "" {
					t.Fatalf("filtered response %q %v", body, filtered.Header)
				}
				req.URL.Path = "/old/path"
				redirected, err := httpClient.Do(req)
				check(t, err)
				redirected.Body.Close()
				if redirected.StatusCode != 307 || redirected.Header.Get("Location") != "https://new.example.com:8443/new?page=1" {
					t.Fatalf("redirect %v", redirected)
				}
				req.URL.Path, req.Host = "/move/path", host+":8888"
				moved, err := httpClient.Do(req)
				check(t, err)
				moved.Body.Close()
				if moved.StatusCode != 302 || moved.Header.Get("Location") != "http://"+host+"/new/path?page=1" {
					t.Fatalf("prefix redirect %v", moved)
				}
				req.URL.Path, req.URL.RawQuery = "/", ""
				for path, want := range map[string]int{"/?mode=v1": 200, "/?mode=v2": 500, "/?Mode=v2": 200,
					"/files/name/123456789012345678?mode=prod": 500,
					"/items/42?mode=prod":                      500, "/items/42/sub?mode=prod": 200, "/items/42?mode=production": 200, "/": 200} {
					req, err := http.NewRequest("GET", "https://127.0.0.1"+path, nil)
					check(t, err)
					req.Host = host
					req.Header.Set("X-Test", "yes")
					res, err := httpClient.Do(req)
					check(t, err)
					res.Body.Close()
					if res.StatusCode != want {
						t.Fatalf("%s got %d", path, res.StatusCode)
					}
				}
				if got := statusFor("/?mode=v2"); got != 200 {
					t.Fatal("missing header matched")
				}
				// Leave the body incomplete after the backend receives the first byte.
				conn, err := tls.Dial("tcp", "127.0.0.1:443", &tls.Config{ServerName: host, RootCAs: pool})
				check(t, err)
				defer conn.Close()
				check(t, conn.SetDeadline(time.Now().Add(2*time.Second)))
				_, err = fmt.Fprintf(conn, "POST /upload HTTP/1.1\r\nHost: %s\r\nContent-Length: 2\r\n\r\na", host)
				check(t, err)
				select {
				case <-uploadStarted:
				case <-time.After(time.Second):
					t.Fatal("upload did not reach backend")
				}
				upload, err := http.ReadResponse(bufio.NewReader(conn), nil)
				check(t, err)
				upload.Body.Close()
				if upload.StatusCode != http.StatusRequestTimeout {
					t.Fatalf("streaming upload returned %d", upload.StatusCode)
				}
				if got := statusFor("/slow"); got != 504 {
					t.Fatalf("slow backend returned %d", got)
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
				other := &http.Client{Timeout: time.Second, Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{ServerName: exact.host, RootCAs: poolExact}}}
				defer other.CloseIdleConnections()
				// Only the certificate selected by SNI determines which authorities can share a connection.
				for _, tc := range []struct {
					client          *http.Client
					authority, path string
					want            int
				}{
					{httpClient, second.host, "/second", 200},
					{httpClient, second.host, "/", 404},
					{httpClient, exact.host, "/second", 200},
					{httpClient, "other.example.com:443", "/second", 200},
					{httpClient, "deep.other.example.com", "/second", 421},
					{httpClient, "app." + longSuffix + ":443", "/second", 200},
					{httpClient, "app." + longSuffix, "/", 404},
					{httpClient, "deep.app." + longSuffix, "/second", 421},
					{httpClient, "outside.example.org", "/", 421},
					{other, exact.host, "/second", 200},
					{other, host, "/", 421},
				} {
					req.Host, req.URL.Path = tc.authority, tc.path
					res, err := tc.client.Do(req)
					check(t, err)
					res.Body.Close()
					if res.ProtoMajor != 2 || res.StatusCode != tc.want {
						t.Fatalf("%s%s returned %s %s, want %d", tc.authority, tc.path, res.Proto, res.Status, tc.want)
					}
				}
				for path, want := range map[string]string{
					"/old":    "http://app.redirect.test/new?q=1",
					"/secure": "https://app.redirect.test/secure?q=1",
					"/custom": "http://app.redirect.test:8080/custom?q=1",
				} {
					request, err := http.NewRequest("GET", "http://127.0.0.1"+path+"?q=1", nil)
					check(t, err)
					request.Host = "app.redirect.test:8888"
					res, err := httpClient.Do(request)
					check(t, err)
					res.Body.Close()
					if res.StatusCode != 302 || res.Header.Get("Location") != want {
						t.Fatalf("%s returned %d %q, want %q", path, res.StatusCode, res.Header.Get("Location"), want)
					}
				}
				req, err := http.NewRequest("GET", "http://127.0.0.1/path", nil)
				check(t, err)
				req.Host = host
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

func TestRetryInterruptedWithdrawal(t *testing.T) {
	r := &reconciler{client: client(), cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	b := backend{name: "shared/web/80", grant: &serviceRef{"HTTPRoute", "apps", "shared", "web"}}
	m := machine{"127.0.0.1": {{host: "app.example.com", rules: []rule{{path: "/", backends: []backend{b}, weights: []int32{1}}}}}}
	check(t, r.publish(t.Context(), map[string]machine{"node": m}))
	old, err := r.cache.GetSnapshot("node")
	check(t, err)
	version := old.GetVersion(xds.ListenerType)
	sub := stream.NewSotwSubscription(nil, true)
	sub.SetReturnedResources(map[string]string{"127.0.0.1/http": version})
	responses := make(chan cache.Response, 1)
	cancel, err := r.cache.CreateWatch(&cache.Request{
		Node: &core.Node{Id: "node"}, TypeUrl: xds.ListenerType, VersionInfo: version,
	}, sub, responses)
	check(t, err)
	defer cancel()

	// Simulate a full response queue when the publishing context expires.
	// SetSnapshot advances the stored version before notifying this watch.
	responses <- nil
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if err := r.newPass(ctx).revokeServices(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected interrupted notification, got %v", err)
	}
	<-responses
	updated, err := r.cache.GetSnapshot("node")
	check(t, err)
	if updated.GetVersion(xds.ListenerType) == version || len(updated.GetResources(xds.ClusterType)) != 0 {
		t.Fatal("withdrawal did not reach the cache")
	}

	// Even without another configuration change or full reconciliation,
	// the waiting client must receive the withdrawal.
	check(t, r.newPass(t.Context()).revokeServices())
	select {
	case response := <-responses:
		if response.GetResponseVersion() != updated.GetVersion(xds.ListenerType) {
			t.Fatal("wrong listener version")
		}
	default:
		t.Fatal("pending watch did not receive the withdrawal")
	}
}
