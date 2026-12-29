// Edge reports local network observations for declared Kubernetes nodes.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/theking90000/chomage/runner"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	node := os.Getenv("NODE_NAME")
	if node == "" {
		log.Fatal("NODE_NAME required")
	}
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal(err)
	}
	cfg.Timeout = 10 * time.Second
	client, err := dynamic.NewForConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}
	a := agent{node, client.Resource(edges)}
	if err := runner.RunContinuously(ctx, a, 10*time.Second, 30*time.Second); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
