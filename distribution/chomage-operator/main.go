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
	"github.com/theking90000/chomage/packages/election"
	"github.com/theking90000/chomage/packages/etcd"
	"github.com/theking90000/chomage/packages/firewall"
	"github.com/theking90000/chomage/packages/flux"
	"github.com/theking90000/chomage/packages/git-sync"
	"github.com/theking90000/chomage/packages/identity"
	"github.com/theking90000/chomage/packages/incluster"
	"github.com/theking90000/chomage/packages/kubernetes"
	"github.com/theking90000/chomage/packages/kubernetes-signer"
	"github.com/theking90000/chomage/packages/machine"
	"github.com/theking90000/chomage/packages/network"
	"github.com/theking90000/chomage/packages/secrets"
	"github.com/theking90000/chomage/packages/storagepool"
	"github.com/theking90000/chomage/packages/talos"
	"github.com/theking90000/chomage/packages/talosenrollment"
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

	// Serialize Talos configuration writes under one lease.
	// Start each timeout only when the previous writer has returned.
	writers := compose.Group{
		timedWriter{firewall.Policies()},
		timedWriter{firewall.Rules()},
		timedWriter{storagepool.New()},
	}
	leader := controller.Config{
		WakeOnReconnect: true,
		Interval:        30 * time.Second,
		Timeout:         time.Duration(len(writers)) * writerTimeout,
		Watches:         slices.Concat(firewall.Watches(), storagepool.Watches(), firewall.PolicyWatches()),
	}
	if err := election.Start(ctx, leases, "chomage-system", "chomage-talos", func(term context.Context) {
		_ = leader.Run(term, incluster.New(writers), watches)
	}); err != nil {
		log.Fatal(err)
	}

	// Every replica runs the independent reconcilers.
	path := os.Getenv("CHOMAGE_IDENTITY_FILE")
	events := slices.Concat(chart.Watches(), flux.Watches(), gitsync.Watches(), credentials.Watches(), kubernetessigner.Watches())
	consumers := gitsync.New()
	if path != "" {
		events = append(events, secrets.Watches()...)
		consumers = identity.Mounted(path, compose.Parallel{consumers, secrets.New()})
	}
	root := incluster.New(compose.Parallel{
		compose.Sequential{chart.Resources(), chart.New()},
		credentials.New(),
		identity.Resources(),
		machine.New(),
		kubernetes.New(),
		kubernetessigner.New(),
		etcd.New(),
		talos.New(),
		network.Resources(),
		talosenrollment.Resources(),
		flux.New(),
		consumers,
	})
	config := controller.Config{
		WakeOnReconnect: true,
		Interval:        30 * time.Second,
		Timeout:         5 * time.Minute,
		Watches:         events,
	}
	if err := config.Run(ctx, root, watches); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

const writerTimeout = time.Minute

type timedWriter struct{ base.Reconciler }

func (w timedWriter) Reconcile(ctx context.Context) (base.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, writerTimeout)
	defer cancel()
	return w.Reconciler.Reconcile(ctx)
}
