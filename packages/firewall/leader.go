package firewall

import (
	"context"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
)

// Start runs the firewall reconciler independently until ctx is canceled.
// Only the lease holder may edit Talos or release a FirewallRule finalizer.
// Leave the lease to expire on shutdown so outstanding calls can drain.
func Start(ctx context.Context, leases coordination.LeasesGetter, firewallRoot base.Reconciler) error {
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
	return nil
}
