// Ingress resolves Edge routes into per-machine Envoy snapshots.
package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	discovery "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	cache "github.com/envoyproxy/go-control-plane/pkg/cache/v3"
	server "github.com/envoyproxy/go-control-plane/pkg/server/v3"
	"github.com/theking90000/chomage/packages/controller"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	u "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

const (
	ns             = "chomage-ingress"
	group          = "gateway.networking.k8s.io"
	controllerName = "ingress.chomage.dev/controller"
	audience       = "ingress.chomage.dev"
)

func resource(group, name string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: group, Version: "v1", Resource: name}
}

var (
	firewallRules = resource("networking.chomage.dev", "firewallrules")
	edges         = resource("edge.chomage.dev", "edges")
	roles         = resource("rbac.authorization.k8s.io", "clusterroles")
	routes        = resource(group, "httproutes")
	tcpRoutes     = resource(group, "tcproutes")
	udpRoutes     = resource(group, "udproutes")
	tlsRoutes     = resource(group, "tlsroutes")
	bindings      = resource("dns.chomage.dev", "dnsbindings")
	certificates  = resource("certs.chomage.dev", "certificates")
	grants        = resource(group, "referencegrants")
	services      = resource("", "services")
	secrets       = resource("", "secrets")
	endpoints     = resource("discovery.k8s.io", "endpointslices")
	reviews       = resource("authentication.k8s.io", "tokenreviews")
)

type object = map[string]any
type reconciler struct {
	firewallSources []any
	client          dynamic.Interface
	cache           cache.SnapshotCache
	previous        map[string]machine
	pending         map[string]machine
	acks            acknowledgements
}

// Serve only state-of-the-world ADS. Bind every request, including requests
// that change node ID mid-stream, to the Pod-bound service account token.
type ads struct {
	discovery.UnimplementedAggregatedDiscoveryServiceServer
	acks   *acknowledgements
	client dynamic.Interface
	cache  cache.SnapshotCache
}

func (a *ads) StreamAggregatedResources(stream discovery.AggregatedDiscoveryService_StreamAggregatedResourcesServer) error {
	ctx := stream.Context()
	tokens := metadata.ValueFromIncomingContext(ctx, "authorization")
	denied := status.Error(codes.PermissionDenied, "expected an Envoy Pod identity")
	if len(tokens) != 1 {
		return denied
	}
	review, err := a.client.Resource(reviews).Create(ctx, &u.Unstructured{Object: object{
		"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "spec": object{"token": tokens[0], "audiences": []any{audience}},
	}}, meta.CreateOptions{})
	if err != nil {
		return status.Error(codes.Unavailable, "cannot create TokenReview")
	}
	ok, _, _ := u.NestedBool(review.Object, "status", "authenticated")
	user, _, _ := u.NestedString(review.Object, "status", "user", "username")
	nodes, _, _ := u.NestedStringSlice(review.Object, "status", "user", "extra", "authentication.kubernetes.io/node-name")
	if !ok || user != "system:serviceaccount:"+ns+":envoy" || len(nodes) != 1 || nodes[0] == "" {
		return denied
	}
	session := &streamState{node: nodes[0], versions: map[string]string{}}
	if a.acks != nil {
		a.acks.Lock()
		if a.acks.streams == nil {
			a.acks.streams = map[*streamState]bool{}
		}
		a.acks.streams[session] = true
		a.acks.Unlock()
		defer func() { a.acks.Lock(); delete(a.acks.streams, session); a.acks.Unlock() }()
	}
	callbacks := server.CallbackFuncs{StreamRequestFunc: func(_ context.Context, _ int64, req *discovery.DiscoveryRequest) error {
		if req.GetNode().GetId() != nodes[0] {
			return denied
		}
		if a.acks != nil && (req.ResponseNonce != "" || req.VersionInfo != "") {
			a.acks.Lock()
			if req.ErrorDetail == nil {
				session.versions[req.TypeUrl] = req.VersionInfo
			} else {
				delete(session.versions, req.TypeUrl)
			}
			a.acks.Unlock()
		}
		if req.ErrorDetail != nil {
			log.Printf("Envoy %s rejected %s configuration (code %d)", nodes[0], req.TypeUrl, req.ErrorDetail.Code)
			// A NACK carries the previous accepted version. Without a delay the
			// cache immediately resends the rejected snapshot on this stream.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(5 * time.Second):
			}
		}
		return nil
	}}
	return server.NewServer(ctx, a.cache, callbacks).StreamAggregatedResources(stream)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client, watches, err := controller.InCluster(10 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	sources, err := parseFirewallSources(os.Getenv("INGRESS_FIREWALL_SOURCES"))
	if err != nil {
		log.Fatal(err)
	}
	r := &reconciler{firewallSources: sources, client: client, cache: cache.NewSnapshotCache(false, cache.IDHash{}, nil)}
	creds, err := credentials.NewServerTLSFromFile("/tls/tls.crt", "/tls/tls.key")
	if err != nil {
		log.Fatal(err)
	}
	listener, err := net.Listen("tcp", ":18000")
	if err != nil {
		log.Fatal(err)
	}
	s := grpc.NewServer(grpc.Creds(creds), grpc.KeepaliveParams(keepalive.ServerParameters{MaxConnectionAge: 15 * time.Minute, MaxConnectionAgeGrace: time.Minute}))
	discovery.RegisterAggregatedDiscoveryServiceServer(s, &ads{client: client, cache: r.cache, acks: &r.acks})
	defer s.Stop()
	go func() {
		if err := s.Serve(listener); err != nil {
			log.Fatal(err)
		}
	}()
	cfg := controller.Config{Interval: 10 * time.Second, Timeout: 2 * time.Minute, Watches: []controller.Watch{
		{Resource: edges}, {Resource: routes, GenerationOnly: true},
		{Resource: tcpRoutes, GenerationOnly: true}, {Resource: udpRoutes, GenerationOnly: true},
		{Resource: tlsRoutes, GenerationOnly: true}, {Resource: services}, {Resource: endpoints},
		{Resource: bindings}, {Resource: certificates}, {Resource: grants},
	}}
	if len(sources) > 0 {
		cfg.Watches = append(cfg.Watches, controller.Watch{Resource: firewallRules, GenerationOnly: true})
	}
	if err := cfg.Run(ctx, r, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
