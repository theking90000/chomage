// Edge reports local network observations for declared Kubernetes nodes.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/theking90000/chomage/packages/controller"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	node := os.Getenv("NODE_NAME")
	if node == "" {
		log.Fatal("NODE_NAME required")
	}
	client, watches, err := controller.InCluster(10 * time.Second)
	if err != nil {
		log.Fatal(err)
	}
	a := agent{node, client.Resource(edges)}
	if err := edgeController.Run(ctx, a, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

var edgeController = controller.Config{
	Interval: 10 * time.Second,
	Timeout:  30 * time.Second,
	// Every node publishes observations to status. Only spec changes need early runs.
	Watches: []controller.Watch{{Resource: edges, GenerationOnly: true}},
}
