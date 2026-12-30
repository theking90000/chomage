package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/election"
	"github.com/theking90000/chomage/packages/incluster"
	"github.com/theking90000/chomage/packages/operator"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Fatal(err)
	}
	leases, err := coordination.NewForConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}
	watches, err := dynamic.NewForConfig(cfg)
	if err != nil {
		log.Fatal(err)
	}
	writers, leader := operator.TalosWriters()
	if err := election.Start(ctx, leases, "chomage-system", "chomage-talos", func(term context.Context) {
		_ = leader.Run(term, incluster.New(writers), watches)
	}); err != nil {
		log.Fatal(err)
	}
	path := os.Getenv("CHOMAGE_IDENTITY_FILE")
	root := incluster.New(operator.New(path))
	config := controller.Config{
		WakeOnReconnect: true,
		Interval:        30 * time.Second,
		Timeout:         5 * time.Minute,
		Watches:         operator.Watches(path),
	}
	if err := config.Run(ctx, root, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
