// Package election runs a reconciler on the holder of a Kubernetes Lease.
package election

import (
	"context"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/runner"
)

// Start uses the Pod's ServiceAccount to compete for the named Lease.
// It returns after starting the election and stops on context cancellation.
// Leave the lease to expire on shutdown so outstanding calls can drain.
func Start(ctx context.Context, namespace, name string, root base.Reconciler) error {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		return err
	}
	leases, err := coordination.NewForConfig(cfg)
	if err != nil {
		return err
	}
	return start(ctx, leases, namespace, name, root)
}

func start(ctx context.Context, leases coordination.LeasesGetter, namespace, name string, root base.Reconciler) error {
	// Client-go cancels the previous callback asynchronously on lease loss.
	// Drain it before reusing the reconciler after a rapid reacquisition.
	var writer sync.Mutex
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock: &resourcelock.LeaseLock{
			LeaseMeta:  metav1.ObjectMeta{Name: name, Namespace: namespace},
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
				_ = runner.RunContinuously(leader, root, 30*time.Second, time.Minute)
			},
			OnStoppedLeading: func() {},
		},
	})
	if err != nil {
		return err
	}
	go func() {
		for ctx.Err() == nil {
			elector.Run(ctx)
		}
	}()
	return nil
}
