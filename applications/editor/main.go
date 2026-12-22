// The editor serves explicit Git transactions. It never applies declarations.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	kustomize "github.com/fluxcd/kustomize-controller/api/v1"
	source "github.com/fluxcd/source-controller/api/v1"
	"github.com/theking90000/chomage/applications/core/api"
	auth "k8s.io/api/authentication/v1"
	authz "k8s.io/api/authorization/v1"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/util/cert"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const namespace = coreapi.EditorNamespace

type server struct {
	kube      client.Client
	binding   client.ObjectKey
	reviewKey [32]byte
	busy      chan struct{}
}

func main() {
	if err := serve(); err != nil {
		log.Fatal("editor unavailable, check the bootstrap binding and editor permissions")
	}
}

func serve() error {
	ns, name, ok := strings.Cut(os.Getenv("BINDING"), "/")
	if !ok || ns != coreapi.DefaultSync || !coreapi.Name(name) {
		return errors.New("invalid binding")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	cfg.Timeout = 10 * time.Second
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{auth.AddToScheme, authz.AddToScheme, core.AddToScheme, source.AddToScheme, kustomize.AddToScheme} {
		if err := register(scheme); err != nil {
			return err
		}
	}
	kube, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		return err
	}
	s := server{kube: kube, binding: client.ObjectKey{Namespace: ns, Name: name}, busy: make(chan struct{}, 1)}
	rand.Read(s.reviewKey[:])
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pair, err := s.certificate(ctx)
	if err != nil {
		return err
	}
	srv := http.Server{
		Addr: ":8443", Handler: s.routes(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 3 * time.Minute, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16384,
		TLSConfig:      &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}},
	}
	// Recreate with fresh in-memory keys before the one-year certificate expires.
	time.AfterFunc(360*24*time.Hour, func() { _ = srv.Shutdown(context.Background()) })
	err = srv.ListenAndServeTLS("", "")
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Only the public CA goes into the bootstrap-owned ConfigMap. Clients read
// it over the authenticated Kubernetes API and refresh it after a restart.
func (s *server) certificate(ctx context.Context) (tls.Certificate, error) {
	chain, key, err := cert.GenerateSelfSignedCertKey(namespace+"."+namespace+".svc", nil, nil)
	if err != nil {
		return tls.Certificate{}, err
	}
	pair, err := tls.X509KeyPair(chain, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	_, ca := pem.Decode(chain)
	var cm core.ConfigMap
	if err = s.kube.Get(ctx, client.ObjectKey{Namespace: namespace, Name: namespace + "-tls"}, &cm); err != nil {
		return tls.Certificate{}, err
	}
	cm.Data = map[string]string{"ca.crt": string(ca)}
	return pair, s.kube.Update(ctx, &cm)
}
