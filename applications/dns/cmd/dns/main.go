// Command dns reconciles declarations and scoped ExternalDNS publication.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/applications/dns/operator"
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
	installationID := os.Getenv("INSTALLATION_ID")
	for {
		delay := 15 * time.Second
		changed, err := operator.Reconcile(ctx, client, installationID, time.Now())
		if changed && err == nil {
			delay = 250 * time.Millisecond
		} else if err != nil && ctx.Err() == nil {
			log.Print("DNS reconciliation incomplete. Check API access and restricted writer bindings. Retrying in 15 seconds.")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
