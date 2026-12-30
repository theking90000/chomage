package firewall

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/client-go/dynamic"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"github.com/theking90000/chomage/base"
	"github.com/theking90000/chomage/packages/controller"
)

// Start runs the firewall reconciler independently until ctx is canceled.
// Only the lease holder may edit Talos or release a FirewallRule finalizer.
// Leave the lease to expire on shutdown so outstanding calls can drain.
func Start(ctx context.Context, leases coordination.LeasesGetter, firewallRoot base.Reconciler) error {
	return StartWithWatches(ctx, leases, firewallRoot, nil)
}

// StartWithWatches scopes both the streams and the writer to one lease term.
func StartWithWatches(ctx context.Context, leases coordination.LeasesGetter, firewallRoot base.Reconciler, client dynamic.Interface) error {
	config := controller.Config{Interval: 30 * time.Second, Timeout: time.Minute}
	if client != nil {
		config.WakeOnReconnect = true
		config.Watches = []controller.Watch{
			{Resource: rules, Revision: ruleRevision},
			{Resource: nodes, Revision: nodeRevision},
		}
	}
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
				_ = config.Run(leader, firewallRoot, client)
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

// Deletion starts with a metadata update while our finalizer holds the rule.
// Ignore our own status writes, particularly changing error messages.
func ruleRevision(obj *unstructured.Unstructured) string {
	return fmt.Sprintf("%d/%t/%t", obj.GetGeneration(), obj.GetDeletionTimestamp() != nil, slices.Contains(obj.GetFinalizers(), finalizer))
}

// Node heartbeats do not change the endpoint used to reach Talos.
func nodeRevision(node *unstructured.Unstructured) string {
	ip, _ := nodeInternalIP(node)
	return ip
}
