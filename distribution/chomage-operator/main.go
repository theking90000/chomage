package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"slices"
	"syscall"
	"time"

	"k8s.io/client-go/dynamic"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
	"github.com/theking90000/chomage/packages/controller"
	"github.com/theking90000/chomage/packages/credentials"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/firewall"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/git-sync"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/incluster"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/secrets"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
)

func operator(path string) base.Reconciler {
	consumers := gitsync.New()
	if path != "" {
		consumers = identity.Mounted(path, compose.Parallel{consumers, secrets.New()})
	}
	return compose.Parallel{
		compose.Sequential{chart.Resources(), chart.New()},
		credentials.New(),
		identity.Resources(),
		machine.New(),
		kubernetes.New(),
		etcd.New(),
		talos.New(),
		network.Resources(),
		talosenrollment.Resources(),
		flux.New(),
		consumers,
	}
}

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
	root := incluster.New(operator(os.Getenv("CHOMAGE_IDENTITY_FILE")))
	if err := firewall.StartWithWatches(ctx, leases, incluster.New(firewall.New()), watches); err != nil {
		log.Fatal(err)
	}
	config := controller.Config{
		WakeOnReconnect: true,
		Interval:        30 * time.Second,
		Timeout:         5 * time.Minute,
		Watches:         slices.Concat(chart.Watches(), flux.Watches(), gitsync.Watches(), credentials.Watches()),
	}
	if os.Getenv("CHOMAGE_IDENTITY_FILE") != "" {
		config.Watches = append(config.Watches, secrets.Watches()...)
	}
	if err := config.Run(ctx, root, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
