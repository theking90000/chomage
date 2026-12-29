// Certs translates namespaced certificate requests and serves a DNS-01 solver.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cert-manager/cert-manager/pkg/acme/webhook/cmd"
	"github.com/theking90000/chomage/packages/controller"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	certificates = schema.GroupVersionResource{Group: "certs.chomage.dev", Version: "v1", Resource: "certificates"}
	managed      = schema.GroupVersionResource{Group: "cert-manager.io", Version: "v1", Resource: "certificates"}
	domains      = schema.GroupVersionResource{Group: "dns.chomage.dev", Version: "v1", Resource: "domains"}
	bindings     = schema.GroupVersionResource{Group: "dns.chomage.dev", Version: "v1", Resource: "dnsbindings"}
)

func main() {
	client, watches, err := controller.InCluster(15 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	if os.Getenv("CERTS_SOLVER") == "true" {
		cmd.RunWebhookServer("acme.chomage.dev", solver{client.Resource(bindings)})
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := controller.Config{Interval: time.Minute, Timeout: 5 * time.Minute, Watches: []controller.Watch{
		{Resource: certificates, GenerationOnly: true}, {Resource: domains, GenerationOnly: true}, {Resource: managed},
	}}
	root, err := bootstrap(client, os.Getenv("CERTS_BOOTSTRAP"))
	if err != nil {
		log.Fatal(err)
	}
	if err := cfg.Run(ctx, append(root, reconciler{client}), watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
