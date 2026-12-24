// Command dns reconciles declarations and scoped ExternalDNS publication.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func main() {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal("Kubernetes API connection or projected identity unavailable")
	}
	cfg.Timeout = 10 * time.Second
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		log.Fatal("Cannot initialize the Kubernetes API client")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	namespace := os.Getenv("DECLARATION_NAMESPACE")
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		log.Fatal("DECLARATION_NAMESPACE must name a single authorized namespace")
	}
	dns := controller{namespace: namespace, installationID: os.Getenv("INSTALLATION_ID")}
	for {
		delay := 15 * time.Second
		changed, err := dns.reconcile(ctx, client, time.Now())
		if changed && err == nil {
			delay = 250 * time.Millisecond
		} else if err != nil && ctx.Err() == nil {
			log.Print("DNS reconciliation incomplete. Check API access and DNS status. Retrying in 15 seconds.")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
