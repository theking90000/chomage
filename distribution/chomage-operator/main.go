package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"github.com/theking90000/chomage/base"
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
	if err := runOperator(ctx, leases, root, incluster.New(firewall.New())); err != nil && ctx.Err() == nil {
		log.Fatal(err)
	}
}

// Only the lease holder may edit Talos or release a FirewallRule finalizer.
// Leave the lease to expire on shutdown so outstanding calls can drain.
func runOperator(ctx context.Context, leases coordination.LeasesGetter, root, firewallRoot base.Reconciler) error {
	// Client-go cancels the previous callback asynchronously on lease loss.
	// Drain it before reusing the reconciler after a rapid reacquisition.
	var writer sync.Mutex
	election, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock: &resourcelock.LeaseLock{
			LeaseMeta:  metav1.ObjectMeta{Name: "chomage-firewall", Namespace: "chomage-system"},
			Client:     leases,
			LockConfig: resourcelock.ResourceLockConfig{Identity: string(uuid.NewUUID())},
		},
		LeaseDuration: 45 * time.Second,
		RenewDeadline: 15 * time.Second,
		RetryPeriod:   3 * time.Second,
		Callbacks: leaderelection.LeaderCallbacks{
			OnStartedLeading: func(leader context.Context) {
				writer.Lock()
				defer writer.Unlock()
				_ = runner.RunContinuously(leader, firewallRoot, 30*time.Second, time.Minute)
			},
			OnStoppedLeading: func() {},
		},
	})
	if err != nil {
		return err
	}
	go func() {
		for ctx.Err() == nil {
			election.Run(ctx)
		}
	}()
	return runner.RunContinuously(ctx, root, 30*time.Second, 5*time.Minute)
}
