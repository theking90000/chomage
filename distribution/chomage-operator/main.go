package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"

	"github.com/theking90000/chomage/packages/chart"
	"github.com/theking90000/chomage/packages/compose"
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
	"github.com/theking90000/chomage/packages/storagepool"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
	"github.com/theking90000/chomage/runner"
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
	consumers := gitsync.New()
	if path := os.Getenv("CHOMAGE_IDENTITY_FILE"); path != "" {
		consumers = identity.Mounted(path, compose.Group{consumers, secrets.New()})
	}
	root := incluster.New(compose.Group{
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
	})
	// Both writers apply full Talos configurations. Keep the existing lease
	// across rolling upgrades and run their passes serially under one leader.
	writers := compose.Group{firewall.New(), storagepool.New()}
	if err := startTalosWriters(ctx, leases, incluster.New(writers)); err != nil {
		log.Fatal(err)
	}
	if err := runner.RunContinuously(ctx, root, 30*time.Second, 5*time.Minute); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}
